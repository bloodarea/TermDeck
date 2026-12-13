// Package transcript stores private session logs with optional streaming secret redaction.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Rooted filesystem operations contain symlinks; buffered secret prefixes flush on Close.
package transcript

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

var (
	ErrInvalidSessionID = errors.New("invalid transcript session ID")
	ErrInvalidName      = errors.New("invalid transcript filename")
	ErrTooLarge         = errors.New("transcript exceeds 5MiB read limit")
	sessionPattern      = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	namePattern         = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}\.log$`)
)

// Writer appends log bytes and serializes writes with idempotent closure.
// With secrets, Write may retain a trailing prefix until the next Write or Close.
type Writer struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	secrets  [][]byte
	pending  []byte
	writeErr error
	closeErr error
	closed   bool
}

// New opens a private timestamped log in dir/sessionID without redaction.
func New(dir, sessionID string) (*Writer, error) {
	return NewWithSecrets(dir, sessionID, nil)
}

// NewWithSecrets redacts nonempty secrets, including matches split across writes.
func NewWithSecrets(dir, sessionID string, secrets []string) (*Writer, error) {
	root, err := sessionRoot(dir, sessionID, true)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := time.Now().Format("20060102-150405") + ".log"
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0600)
	if err != nil {
		return nil, fmt.Errorf("open transcript: %w", err)
	}
	if err := file.Chmod(0600); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("set transcript permissions: %w", err)
	}
	w := &Writer{file: file, path: filepath.Join(dir, sessionID, name)}
	for _, secret := range secrets {
		if secret != "" {
			w.secrets = append(w.secrets, []byte(secret))
		}
	}
	// Prefer longest matches when secrets overlap at the same position.
	sort.SliceStable(w.secrets, func(i, j int) bool { return len(w.secrets[i]) > len(w.secrets[j]) })
	return w, nil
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

// Write appends raw bytes, or their redacted representation when secrets exist.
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
	if len(w.secrets) == 0 {
		n, err := w.file.Write(p)
		if err == nil && n != len(p) {
			err = io.ErrShortWrite
		}
		w.writeErr = err
		return n, err
	}
	w.pending = append(w.pending, p...)
	if err := w.flush(false); err != nil {
		w.writeErr = err
		return 0, err
	}
	return len(p), nil
}

func (w *Writer) flush(final bool) error {
	var out bytes.Buffer
	consumed := 0
	for consumed < len(w.pending) {
		rest := w.pending[consumed:]
		match, partial := 0, false
		for _, secret := range w.secrets {
			if len(rest) < len(secret) && bytes.HasPrefix(secret, rest) && !final {
				partial = true
				break
			}
			if bytes.HasPrefix(rest, secret) {
				match = len(secret)
				break
			}
		}
		if partial {
			break
		}
		if match != 0 {
			out.WriteString("***")
			consumed += match
		} else {
			out.WriteByte(rest[0])
			consumed++
		}
	}
	if out.Len() != 0 {
		if n, err := w.file.Write(out.Bytes()); err != nil {
			return err
		} else if n != out.Len() {
			return io.ErrShortWrite
		}
	}
	w.pending = append(w.pending[:0], w.pending[consumed:]...)
	return nil
}

// Close flushes any unmatched trailing bytes and closes the log once.
func (w *Writer) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return w.closeErr
	}
	w.closed = true
	if w.writeErr == nil && len(w.secrets) != 0 {
		w.writeErr = w.flush(true)
	}
	w.closeErr = errors.Join(w.writeErr, w.file.Close())
	w.pending = nil
	w.secrets = nil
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
