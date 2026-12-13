// Protocol dispatch tests verify SSH compatibility, authorization precedence and explicit failures.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package terminal

import (
	"context"
	"errors"
	"io"
	"termdeck/internal/auth"
	"termdeck/internal/session"
	"testing"
)

type protocolRepo struct {
	s   session.Session
	err error
}

func (r protocolRepo) Get(context.Context, string) (session.Session, error) { return r.s, r.err }
func TestProtocolDispatch(t *testing.T) {
	ctx := context.Background()
	called := false
	ssh := func(context.Context, string, int, int, io.Writer) (Channel, error) { called = true; return nil, nil }
	for _, p := range []string{"", "ssh"} {
		called = false
		_, e := ProtocolFactory(protocolRepo{s: session.Session{Protocol: p}}, ssh)(ctx, "id", 80, 24, io.Discard)
		if e != nil || !called {
			t.Fatal("SSH compatibility", e)
		}
	}
	called = false
	_, e := ProtocolFactory(protocolRepo{err: auth.ErrForbidden}, ssh)(ctx, "id", 80, 24, io.Discard)
	if !errors.Is(e, auth.ErrForbidden) || called {
		t.Fatal("authorization bypass", e)
	}
	for _, p := range []string{"serial", "unknown"} {
		called = false
		c, e := ProtocolFactory(protocolRepo{s: session.Session{Protocol: p}}, ssh)(ctx, "id", 80, 24, io.Discard)
		if c != nil || e == nil || called {
			t.Fatal("bad dispatch", p, e)
		}
	}
}
