// Package sftp provides POSIX remote operations over verified, reusable SSH transports.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Public errors never contain native paths or server-provided error strings.
package sftp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	psftp "github.com/pkg/sftp"
	xssh "golang.org/x/crypto/ssh"
	sshhub "termdeck/internal/ssh"
)

var (
	ErrPathEscapes = errors.New("forbidden")
	ErrConflict    = errors.New("conflict")
	ErrInvalid     = errors.New("invalid")
)

const TextLimit = 1 << 20

type Entry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	IsDir   bool      `json:"isDir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
	Symlink bool      `json:"symlink"`
	Owner   string    `json:"owner"`
	Group   string    `json:"group"`
}
type FileSystem interface {
	List(string) ([]Entry, error)
	Mkdir(string) error
	Rename(string, string) error
	Chmod(string, os.FileMode) error
	Remove(string, bool) error
	Stat(string) (os.FileInfo, error)
	Open(string) (io.ReadCloser, error)
	Create(string, bool) (io.WriteCloser, error)
}

func Normalize(p string) (string, error) {
	if strings.ContainsAny(p, "\\\x00") {
		return "", ErrPathEscapes
	}
	depth := 0
	for _, c := range strings.Split(p, "/") {
		if c == ".." {
			depth--
			if depth < 0 {
				return "", ErrPathEscapes
			}
		} else if c != "" && c != "." {
			depth++
		}
	}
	return path.Clean("/" + p), nil
}
func ErrorCode(err error) (int, string) {
	var status *psftp.StatusError
	switch {
	case errors.Is(err, ErrPathEscapes), os.IsPermission(err):
		return 403, "forbidden"
	case os.IsNotExist(err):
		return 404, "not_found"
	case errors.Is(err, ErrConflict), os.IsExist(err):
		return 409, "conflict"
	case errors.Is(err, ErrInvalid):
		return 422, "invalid"
	case errors.As(err, &status):
		switch status.Code {
		case 2, 10:
			return 404, "not_found"
		case 3:
			return 403, "forbidden"
		case 4, 11, 18:
			return 409, "conflict"
		}
	}
	return 500, "internal"
}
func entry(p string, fi os.FileInfo) Entry {
	e := Entry{Name: fi.Name(), Path: path.Join(p, fi.Name()), IsDir: fi.IsDir(), Size: fi.Size(), Mode: fmt.Sprintf("%04o", fi.Mode().Perm()), ModTime: fi.ModTime().UTC(), Symlink: fi.Mode()&os.ModeSymlink != 0}
	if a, ok := fi.Sys().(*psftp.FileStat); ok {
		e.Owner = fmt.Sprint(a.UID)
		e.Group = fmt.Sprint(a.GID)
	}
	return e
}

type Remote struct{ c *psftp.Client }

// checked rejects symlink traversal, including the final component; recursion never follows links.
func (r *Remote) checked(p string) (string, error) {
	p, e := Normalize(p)
	if e != nil {
		return "", e
	}
	cur := "/"
	for _, part := range strings.Split(strings.TrimPrefix(p, "/"), "/") {
		if part == "" {
			continue
		}
		cur = path.Join(cur, part)
		fi, err := r.c.Lstat(cur)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", ErrPathEscapes
		}
	}
	return p, nil
}
func (r *Remote) List(p string) ([]Entry, error) {
	p, e := r.checked(p)
	if e != nil {
		return nil, e
	}
	fis, e := r.c.ReadDir(p)
	out := []Entry{}
	for _, fi := range fis {
		out = append(out, entry(p, fi))
	}
	return out, e
}
func (r *Remote) Mkdir(p string) error {
	p, e := r.checked(p)
	if e != nil {
		return e
	}
	return r.c.Mkdir(p)
}
func (r *Remote) Rename(a, b string) error {
	a, e := r.checked(a)
	if e != nil {
		return e
	}
	b, e = r.checked(b)
	if e != nil {
		return e
	}
	if _, e = r.c.Lstat(b); e == nil {
		return ErrConflict
	} else if !os.IsNotExist(e) {
		return e
	}
	return r.c.Rename(a, b)
}

// Commit uses the server's atomic POSIX rename extension for explicit overwrites.
func (r *Remote) Commit(part, to string, overwrite bool) error {
	part, e := r.checked(part)
	if e != nil {
		return e
	}
	to, e = r.checked(to)
	if e != nil {
		return e
	}
	if !overwrite {
		return r.Rename(part, to)
	}
	if fi, e := r.c.Lstat(to); e == nil && !fi.Mode().IsRegular() {
		return ErrConflict
	} else if e != nil && !os.IsNotExist(e) {
		return e
	}
	return r.c.PosixRename(part, to)
}
func (r *Remote) Chmod(p string, m os.FileMode) error {
	p, e := r.checked(p)
	if e != nil {
		return e
	}
	return r.c.Chmod(p, m)
}
func (r *Remote) Stat(p string) (os.FileInfo, error) {
	p, e := r.checked(p)
	if e != nil {
		return nil, e
	}
	return r.c.Lstat(p)
}
func (r *Remote) Open(p string) (io.ReadCloser, error) {
	p, e := r.checked(p)
	if e != nil {
		return nil, e
	}
	fi, e := r.c.Lstat(p)
	if e != nil {
		return nil, e
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrConflict
	}
	return r.c.Open(p)
}
func (r *Remote) Create(p string, overwrite bool) (io.WriteCloser, error) {
	p, e := r.checked(p)
	if e != nil {
		return nil, e
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	return r.c.OpenFile(p, flags)
}
func (r *Remote) Remove(p string, recursive bool) error {
	p, e := r.checked(p)
	if e != nil {
		return e
	}
	if p == "/" {
		return ErrPathEscapes
	}
	fi, e := r.c.Lstat(p)
	if e != nil {
		return e
	}
	if fi.IsDir() {
		children, e := r.c.ReadDir(p)
		if e != nil {
			return e
		}
		if len(children) > 0 && !recursive {
			return ErrConflict
		}
		for _, c := range children {
			if c.Mode()&os.ModeSymlink != 0 {
				if e = r.c.Remove(path.Join(p, c.Name())); e != nil {
					return e
				}
			} else if e = r.Remove(path.Join(p, c.Name()), true); e != nil {
				return e
			}
		}
		return r.c.RemoveDirectory(p)
	}
	return r.c.Remove(p)
}

type cached struct {
	transport *xssh.Client
	remote    *Remote
}

// Dedicated is a Remote bound to its own SSH transport. It is opened for
// parallel transfer workers and releases both the SFTP session and transport
// when Close is called.
type Dedicated struct {
	*Remote
	transport *xssh.Client
}

func (d *Dedicated) Close() error {
	err := d.Remote.c.Close()
	_ = d.transport.Close()
	return err
}

type Manager struct {
	hub     *sshhub.Hub
	mu      sync.Mutex
	clients map[string]cached
}

func New(h *sshhub.Hub) *Manager { return &Manager{hub: h, clients: map[string]cached{}} }
func (m *Manager) Client(ctx context.Context, id string) (*Remote, error) {
	c, e := m.hub.Connect(ctx, id)
	if e != nil {
		return nil, e
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.clients[id]; ok {
		if old.transport == c {
			m.hub.Release(id, c)
			return old.remote, nil
		}
		_ = old.remote.c.Close()
		m.hub.Release(id, old.transport)
		delete(m.clients, id)
	}
	// Concurrent writes let a single large Write() overlap multiple SFTP
	// packet round trips; sequential writes cap throughput at one packet per RTT.
	sc, e := psftp.NewClient(c, psftp.UseConcurrentWrites(true))
	if e != nil {
		m.hub.Release(id, c)
		return nil, e
	}
	r := &Remote{c: sc}
	m.clients[id] = cached{c, r}
	return r, nil
}

// Dial opens a dedicated, uncached transport and SFTP client for one parallel
// transfer worker. Authorization and host-key verification match Client.
func (m *Manager) Dial(ctx context.Context, id string) (*Dedicated, error) {
	c, e := m.hub.DialFresh(ctx, id)
	if e != nil {
		return nil, e
	}
	// NewClient waits for the subsystem handshake without a context. A pause
	// must also interrupt a server that never responds to this request.
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	sc, e := psftp.NewClient(c, psftp.UseConcurrentWrites(true))
	stop()
	if err := ctx.Err(); err != nil {
		_ = c.Close()
		if sc != nil {
			_ = sc.Close()
		}
		return nil, err
	}
	if e != nil {
		_ = c.Close()
		return nil, e
	}
	return &Dedicated{Remote: &Remote{c: sc}, transport: c}, nil
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, c := range m.clients {
		_ = c.remote.c.Close()
		m.hub.Release(id, c.transport)
		delete(m.clients, id)
	}
}

// Copy streams regular files and recursively walks directories only when explicitly allowed.
func Copy(fs FileSystem, from, to string, recursive, overwrite bool) error {
	a, e := Normalize(from)
	if e != nil {
		return e
	}
	b, e := Normalize(to)
	if e != nil {
		return e
	}
	if a == "/" || a == b || strings.HasPrefix(b, a+"/") {
		return ErrConflict
	}
	fi, e := fs.Stat(from)
	if e != nil {
		return e
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return ErrPathEscapes
	}
	if _, e = fs.Stat(to); e == nil {
		if !overwrite {
			return ErrConflict
		}
		if fi.IsDir() {
			return ErrConflict
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if fi.IsDir() {
		if !recursive {
			return ErrConflict
		}
		if e = fs.Mkdir(to); e != nil {
			return e
		}
		children, e := fs.List(from)
		if e != nil {
			return e
		}
		for _, c := range children {
			if e = Copy(fs, c.Path, path.Join(to, c.Name), true, overwrite); e != nil {
				return e
			}
		}
		return nil
	}
	if !fi.Mode().IsRegular() {
		return ErrConflict
	}
	src, e := fs.Open(from)
	if e != nil {
		return e
	}
	defer src.Close()
	dst, e := fs.Create(to, overwrite)
	if e != nil {
		return e
	}
	_, e = io.Copy(dst, src)
	ce := dst.Close()
	if e != nil {
		return e
	}
	return ce
}
func Read(fs FileSystem, p string) (string, error) {
	f, e := fs.Open(p)
	if e != nil {
		return "", e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, TextLimit+1))
	if e != nil {
		return "", e
	}
	if len(b) > TextLimit {
		return "", ErrInvalid
	}
	return string(b), nil
}
func Write(fs FileSystem, p, content string) error {
	if len(content) > TextLimit {
		return ErrInvalid
	}
	f, e := fs.Create(p, true)
	if e != nil {
		return e
	}
	_, e = io.WriteString(f, content)
	ce := f.Close()
	if e != nil {
		return e
	}
	return ce
}
