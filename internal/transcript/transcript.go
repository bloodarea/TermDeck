// Package transcript stores private session logs with streaming privacy redaction.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Rooted filesystem operations contain symlinks; buffered secret prefixes flush on Close.
package transcript

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"termdeck/internal/privacy"
)

var (
	ErrInvalidSessionID = errors.New("invalid transcript session ID")
	ErrInvalidName      = errors.New("invalid transcript filename")
	ErrTooLarge         = errors.New("transcript exceeds 5MiB read limit")
	sessionPattern      = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	namePattern         = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}\.log$`)
)

// Writer appends log bytes and serializes writes with idempotent closure.
// Write may retain a trailing prefix until the next Write or Close.
type Writer struct {
	mu         sync.Mutex
	file       *os.File
	path       string
	scanner    *privacy.Scanner
	stream     *privacy.Stream
	failClosed bool
	writeErr   error
	closeErr   error
	closed     bool
}

// New opens a private timestamped log in dir/sessionID using the default privacy scanner.
func New(dir, sessionID string) (*Writer, error) {
	return NewWithScanner(dir, sessionID, privacy.Default())
}

// NewWithSecrets combines the current global rules with literal caller secrets.
func NewWithSecrets(dir, sessionID string, secrets []string) (*Writer, error) {
	sanitized := sanitizeSecrets(secrets)
	scanner, err := privacy.New(privacy.Options{
		PII:         true,
		PersonNames: true,
		Custom:      privacy.Rules(),
		Secrets:     sanitized,
	})
	if err != nil {
		return nil, fmt.Errorf("configure transcript privacy scanner: %w", err)
	}
	return NewWithScanner(dir, sessionID, scanner)
}

func sanitizeSecrets(secrets []string) []string {
	if len(secrets) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(secrets))
	filtered := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if len([]rune(secret)) < 2 || strings.TrimSpace(secret) == "" {
			continue
		}
		if _, ok := seen[secret]; ok {
			continue
		}
		seen[secret] = struct{}{}
		filtered = append(filtered, secret)
	}
	return filtered
}

// NewWithScanner opens a private timestamped log with a streaming scanner.
// A nil scanner selects the default privacy scanner.
func NewWithScanner(dir, sessionID string, scanner *privacy.Scanner) (*Writer, error) {
	if scanner == nil {
		scanner = privacy.Default()
	}
	root, err := sessionRoot(dir, sessionID, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, name, err := createLogFile(root, time.Now())
	if err != nil {
		return nil, err
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("set transcript permissions: %w", err)
	}
	return &Writer{
		file:    file,
		path:    filepath.Join(dir, sessionID, name),
		scanner: scanner,
		stream:  scanner.NewStream(),
	}, nil
}

func createLogFile(root *os.Root, now time.Time) (*os.File, string, error) {
	base := now.Format("20060102-150405.000000000")
	for suffix := 0; suffix < 10000; suffix++ {
		name := base
		if suffix != 0 {
			name += fmt.Sprintf("-%d", suffix)
		}
		name += ".log"
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			return file, name, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return nil, "", fmt.Errorf("open transcript: %w", err)
	}
	return nil, "", fmt.Errorf("open transcript: %w", fs.ErrExist)
}

func sessionRoot(dir, sessionID string, create bool) (*os.Root, error) {
	if !sessionPattern.MatchString(sessionID) || sessionID == "." || sessionID == ".." {
		return nil, ErrInvalidSessionID
	}
	if dir == "" {
		return nil, errors.New("transcript directory is empty")
	}
	if create {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, fmt.Errorf("create transcript directory: %w", err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if create {
		if err := root.MkdirAll(sessionID, 0700); err != nil {
			return nil, err
		}
	}
	return root.OpenRoot(sessionID)
}

// Write appends bytes only after the privacy stream settles their redaction boundaries.
// The returned count is the number of input bytes accepted, including buffered bytes.
func (w *Writer) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	if len(p) == 0 {
		return 0, nil
	}
	out := w.maskOutput(func() []byte { return w.stream.Write(p) })
	if err := w.writeOutput(out); err != nil {
		w.writeErr = err
		return 0, err
	}
	return len(p), nil
}

func (w *Writer) writeOutput(out []byte) error {
	if len(out) == 0 {
		return nil
	}
	n, err := w.file.Write(out)
	if err != nil {
		return err
	}
	if n != len(out) {
		return io.ErrShortWrite
	}
	return nil
}

// maskOutput never returns partially masked output when a scanner panics.
// The caller holds mu; all future bytes remain blocked after a failure.
func (w *Writer) maskOutput(operation func() []byte) (out []byte) {
	if w.failClosed {
		return []byte("***")
	}
	defer func() {
		if recover() != nil {
			w.failClosed = true
			w.stream = nil // discard the possibly tainted suffix permanently
			out = []byte("***")
		}
	}()
	return operation()
}

// Close flushes any unmatched trailing bytes and closes the log once.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeErr
	}
	w.closed = true
	if w.writeErr == nil && !w.failClosed {
		out := w.maskOutput(func() []byte { return w.stream.Flush() })
		w.writeErr = w.writeOutput(out)
	}
	w.closeErr = errors.Join(w.writeErr, w.file.Close())
	w.stream = nil
	w.scanner = nil
	return w.closeErr
}

// Path returns the log's creation path without exposing its contents.
func (w *Writer) Path() string { return w.path }

// Entry describes a regular session log without exposing its contents.
type Entry struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
}

// List returns sorted regular log filenames for one contained session directory.
func List(dir, sessionID string) ([]string, error) {
	entries, err := ListEntries(dir, sessionID)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	return names, nil
}

// ListEntries returns sorted log metadata using the same rooted path boundary.
func ListEntries(dir, sessionID string) ([]Entry, error) {
	root, err := sessionRoot(dir, sessionID, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	logs := make([]Entry, 0, len(entries))
	for _, entry := range entries {
		if !namePattern.MatchString(entry.Name()) || !entry.Type().IsRegular() {
			continue
		}
		info, err := root.Lstat(entry.Name())
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			logs = append(logs, Entry{Name: entry.Name(), Size: info.Size(), ModTime: info.ModTime()})
		}
	}
	return logs, nil
}

// Read reads one regular log and rejects filenames or symlinks escaping the session.
func Read(dir, sessionID, name string) ([]byte, error) {
	if !namePattern.MatchString(name) {
		return nil, ErrInvalidName
	}
	root, err := sessionRoot(dir, sessionID, false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrInvalidName
	}
	const limit = 5 << 20
	if info.Size() > limit {
		return nil, ErrTooLarge
	}
	// Bound allocation even if another writer grows the file after Stat.
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}
