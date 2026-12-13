// Probe tests require actual TCP data and reject silent/closed endpoints.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package telnet

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"
)

func TestProbeReadyAndTimeout(t *testing.T) {
	for _, ready := range []bool{true, false} {
		ln, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			p, e := ln.Accept()
			if e != nil {
				return
			}
			defer p.Close()
			if ready {
				_, _ = p.Write([]byte("TERMDECK-TELNET ready\r\n"))
			}
			b := make([]byte, 1)
			_, _ = p.Read(b)
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		e = Probe(ctx, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port)
		cancel()
		_ = ln.Close()
		<-done
		if ready && e != nil {
			t.Fatal(e)
		}
		if !ready && (e == nil || !strings.Contains(e.Error(), "timeout")) {
			t.Fatal("silent TCP endpoint accepted", e)
		}
	}
}
