// Telnet tests cover fragmented negotiation, escaped IAC, NAWS and real TCP cleanup.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package telnet

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync"
	"testing"
	"time"
)

type memoryConn struct {
	net.Conn
	chunks   [][]byte
	response bytes.Buffer
}

func (m *memoryConn) Read(p []byte) (int, error) {
	if len(m.chunks) == 0 {
		return 0, io.EOF
	}
	b := m.chunks[0]
	m.chunks = m.chunks[1:]
	return copy(p, b), nil
}
func (m *memoryConn) Write(p []byte) (int, error) { return m.response.Write(p) }
func TestIACFragments(t *testing.T) {
	m := &memoryConn{chunks: [][]byte{{iac}, {will}, {echo}, {iac, do}, {naws}, {iac, will, 99}, {iac, sb, 24, 1, iac}, {se}, {'h', iac}, {iac, 'i'}}}
	c := &client{Conn: m, cols: 255, rows: 30}
	out, e := io.ReadAll(c)
	if e != nil || !bytes.Equal(out, []byte{'h', iac, 'i'}) {
		t.Fatal(out, e)
	}
	want := []byte{iac, do, echo, iac, will, naws, iac, sb, naws, 0, 255, 255, 0, 30, iac, se, iac, dont, 99}
	if !bytes.Equal(m.response.Bytes(), want) {
		t.Fatalf("negotiation=%v", m.response.Bytes())
	}
	if e = c.resize(80, 24); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Write([]byte{iac}); e != nil {
		t.Fatal(e)
	}
	if !bytes.HasSuffix(m.response.Bytes(), []byte{iac, iac}) {
		t.Fatal("IAC not escaped")
	}
}
func TestTCPAndCancel(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	closed := make(chan struct{})
	go func() {
		p, e := ln.Accept()
		if e != nil {
			return
		}
		defer p.Close()
		_, _ = p.Write([]byte("ready"))
		_, _ = io.Copy(io.Discard, p)
		close(closed)
	}()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &signalWriter{ready: make(chan struct{})}
	c, e := Open(ctx, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port, 80, 24, out)
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	select {
	case <-out.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("no TCP output")
	}
	cancel()
	_ = c.Wait()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("socket leaked")
	}
}

type signalWriter struct {
	once  sync.Once
	ready chan struct{}
}

func (s *signalWriter) Write(p []byte) (int, error) {
	s.once.Do(func() { close(s.ready) })
	return len(p), nil
}
