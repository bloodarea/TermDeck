// Local confines server-side file operations to an opened root and rejects symlink traversal.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// .tmp is reserved for transfers; public names are root-relative, never native absolute paths.
package sftp

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

type Local struct{ root *os.Root }

func NewLocal(root string) (*Local, error) {
	if e := os.MkdirAll(root, 0700); e != nil {
		return nil, e
	}
	r, e := os.OpenRoot(root)
	if e != nil {
		return nil, e
	}
	return &Local{r}, nil
}
func (l *Local) Close() error { return l.root.Close() }
func (l *Local) checked(p string) (string, error) {
	if p == "/" || p == "" {
		return ".", nil
	}
	if strings.HasPrefix(p, "/") || filepath.IsAbs(p) || filepath.VolumeName(p) != "" || strings.ContainsAny(p, "\\:\x00") {
		return "", ErrPathEscapes
	}
	n, e := Normalize(p)
	if e != nil {
		return "", e
	}
	n = strings.TrimPrefix(n, "/")
	if n == "" {
		n = "."
	}
	if n == ".tmp" || strings.HasPrefix(n, ".tmp/") {
		return "", ErrPathEscapes
	}
	cur := ""
	for _, c := range strings.Split(n, "/") {
		cur = filepath.Join(cur, c)
		fi, e := l.root.Lstat(cur)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return "", ErrPathEscapes
		}
	}
	return n, nil
}
func (l *Local) List(p string) ([]Entry, error) {
	n, e := l.checked(p)
	if e != nil {
		return nil, e
	}
	f, e := l.root.Open(n)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	fis, e := f.Readdir(-1)
	out := []Entry{}
	base := strings.TrimPrefix(filepath.ToSlash(n), "./")
	if base == "." {
		base = ""
	}
	for _, fi := range fis {
		if n == "." && fi.Name() == ".tmp" {
			continue
		}
		out = append(out, entry(base, fi))
	}
	return out, e
}
func (l *Local) Mkdir(p string) error {
	n, e := l.checked(p)
	if e != nil {
		return e
	}
	return l.root.Mkdir(n, 0700)
}
func (l *Local) Rename(a, b string) error {
	a, e := l.checked(a)
	if e != nil {
		return e
	}
	b, e = l.checked(b)
	if e != nil {
		return e
	}
	if a == "." || b == "." {
		return ErrPathEscapes
	}
	if _, e = l.root.Lstat(b); e == nil {
		return ErrConflict
	} else if !os.IsNotExist(e) {
		return e
	}
	return l.root.Rename(a, b)
}
func (l *Local) Chmod(p string, m os.FileMode) error {
	n, e := l.checked(p)
	if e != nil {
		return e
	}
	if n == "." {
		return ErrPathEscapes
	}
	return l.root.Chmod(n, m)
}
func (l *Local) Stat(p string) (os.FileInfo, error) {
	n, e := l.checked(p)
	if e != nil {
		return nil, e
	}
	return l.root.Lstat(n)
}
func (l *Local) Open(p string) (io.ReadCloser, error) {
	n, e := l.checked(p)
	if e != nil {
		return nil, e
	}
	f, e := l.root.Open(n)
	if e != nil {
		return nil, e
	}
	fi, e := f.Stat()
	if e != nil || !fi.Mode().IsRegular() {
		f.Close()
		if e != nil {
			return nil, e
		}
		return nil, ErrConflict
	}
	return f, nil
}
func (l *Local) Create(p string, overwrite bool) (io.WriteCloser, error) {
	n, e := l.checked(p)
	if e != nil {
		return nil, e
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	return l.root.OpenFile(n, flags, 0600)
}
func (l *Local) Remove(p string, recursive bool) error {
	n, e := l.checked(p)
	if e != nil {
		return e
	}
	if n == "." {
		return ErrPathEscapes
	}
	fi, e := l.root.Lstat(n)
	if e != nil {
		return e
	}
	if fi.IsDir() {
		children, e := l.List(p)
		if e != nil {
			return e
		}
		if len(children) > 0 && !recursive {
			return ErrConflict
		}
		if recursive {
			return l.root.RemoveAll(n)
		}
	}
	return l.root.Remove(n)
}

// Publish moves a private transfer part into a checked destination. No-overwrite uses an atomic hard link.
func (l *Local) Publish(part, to string, overwrite bool) error {
	n, e := l.checked(to)
	if e != nil {
		return e
	}
	if n == "." {
		return ErrPathEscapes
	}
	if overwrite {
		return l.root.Rename(part, n)
	}
	if e = l.root.Link(part, n); e != nil {
		return e
	}
	return l.root.Remove(part)
}
func (l *Local) Temp(id string) (io.WriteCloser, string, error) {
	if strings.ContainsAny(id, "/\\.") {
		return nil, "", ErrInvalid
	}
	if fi, e := l.root.Lstat(".tmp"); e == nil && fi.Mode()&os.ModeSymlink != 0 {
		return nil, "", ErrPathEscapes
	}
	if e := l.root.MkdirAll(".tmp", 0700); e != nil {
		return nil, "", e
	}
	name := ".tmp/" + id + ".part"
	f, e := l.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	return f, name, e
}
func (l *Local) Discard(part string) error {
	if !strings.HasPrefix(part, ".tmp/") || strings.Contains(part, "..") {
		return ErrPathEscapes
	}
	return l.root.Remove(part)
}

// CleanupStaging removes crash leftovers from the reserved transfer staging directory.
// The directory is hidden from every public local listing and serves no other purpose.
func (l *Local) CleanupStaging() error {
	fi, e := l.root.Lstat(".tmp")
	if os.IsNotExist(e) {
		return nil
	}
	if e != nil {
		return e
	}
	if !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	f, e := l.root.Open(".tmp")
	if e != nil {
		return e
	}
	entries, readErr := f.Readdir(-1)
	closeErr := f.Close()
	if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	for _, entry := range entries {
		if entry.Mode().IsRegular() {
			_ = l.root.Remove(".tmp/" + entry.Name())
		}
	}
	return nil
}
