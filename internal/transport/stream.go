// Package transport adapts closeable byte streams to terminal channel lifetimes.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Close must unblock the reader; output completion is observed before Wait returns.
package transport

import (
	"context"
	"io"
	"sync"
)

type Channel interface {
	io.WriteCloser
	Resize(int, int) error
	Wait() error
}

type Stream struct {
	io.ReadWriteCloser
	done   chan struct{}
	once   sync.Once
	err    error
	resize func(int, int) error
	stop   func() bool
}

func NewStream(ctx context.Context, rw io.ReadWriteCloser, out io.Writer, resize func(int, int) error) *Stream {
	s := &Stream{ReadWriteCloser: rw, done: make(chan struct{}), resize: resize}
	s.stop = context.AfterFunc(ctx, func() { _ = s.Close() })
	go func() { _, s.err = io.Copy(out, rw); _ = s.Close(); close(s.done) }()
	return s
}
func (s *Stream) Close() error {
	var err error
	s.once.Do(func() { err = s.ReadWriteCloser.Close() })
	return err
}
func (s *Stream) Wait() error { <-s.done; s.stop(); return s.err }
func (s *Stream) Resize(cols, rows int) error {
	if s.resize != nil {
		return s.resize(cols, rows)
	}
	return nil
}
