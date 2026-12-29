// Reopen transfer parts at the last acknowledged byte, never creating missing files.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Callers own the checkpoint. A disconnected write may have landed beyond that offset.
package sftp

import (
	"io"
	"os"
	"strings"
)

type seekablePart interface {
	io.WriteCloser
	io.Seeker
	Stat() (os.FileInfo, error)
	Truncate(int64) error
}

func positionPart(f seekablePart, offset int64) (io.WriteCloser, error) {
	info, err := f.Stat()
	if err == nil && (!info.Mode().IsRegular() || offset < 0 || info.Size() < offset) {
		err = ErrConflict
	}
	if err == nil && info.Size() != offset {
		err = f.Truncate(offset)
	}
	if err == nil {
		var pos int64
		pos, err = f.Seek(offset, io.SeekStart)
		if err == nil && pos != offset {
			err = ErrConflict
		}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (r *Remote) OpenResume(p string, offset int64) (io.WriteCloser, error) {
	p, err := r.checked(p)
	if err != nil {
		return nil, err
	}
	info, err := r.c.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrConflict
	}
	f, err := r.c.OpenFile(p, os.O_WRONLY)
	if err != nil {
		return nil, err
	}
	return positionPart(f, offset)
}

func (l *Local) OpenResume(p string, offset int64) (io.WriteCloser, error) {
	n, err := l.checked(p)
	if err != nil {
		return nil, err
	}
	f, err := l.root.OpenFile(n, os.O_WRONLY, 0)
	if err != nil {
		return nil, err
	}
	return positionPart(f, offset)
}

// OpenTemp is restricted to an existing private stage identified by a manager-issued ID.
func (l *Local) OpenTemp(id string) (*os.File, error) {
	if id == "" || strings.ContainsAny(id, "/\\.:\x00") {
		return nil, ErrInvalid
	}
	name := ".tmp/" + id + ".part"
	for _, p := range []string{".tmp", name} {
		info, err := l.root.Lstat(p)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || p == name && !info.Mode().IsRegular() {
			return nil, ErrPathEscapes
		}
	}
	return l.root.OpenFile(name, os.O_RDWR, 0)
}

func (l *Local) ResumeTemp(id string, offset int64) (io.WriteCloser, error) {
	f, err := l.OpenTemp(id)
	if err != nil {
		return nil, err
	}
	return positionPart(f, offset)
}
