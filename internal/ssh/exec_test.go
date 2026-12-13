// SSH exec tests verify real protocol channel output, failure and cancellation boundaries.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package ssh

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	xssh "golang.org/x/crypto/ssh"
)

func execClient(t *testing.T) *xssh.Client {
	t.Helper()
	_, signer := key(t)
	cfg := &xssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		defer raw.Close()
		conn, channels, requests, err := xssh.NewServerConn(raw, cfg)
		if err != nil {
			return
		}
		defer conn.Close()
		go xssh.DiscardRequests(requests)
		for incoming := range channels {
			channel, requests, err := incoming.Accept()
			if err != nil {
				return
			}
			go func() {
				defer channel.Close()
				for req := range requests {
					if req.Type != "exec" {
						_ = req.Reply(false, nil)
						continue
					}
					var command struct{ Command string }
					if xssh.Unmarshal(req.Payload, &command) != nil {
						return
					}
					_ = req.Reply(true, nil)
					status := uint32(0)
					switch command.Command {
					case "normal":
						_, _ = io.WriteString(channel, "Linux\n")
					case "failure":
						status = 1
						_, _ = io.WriteString(channel.Stderr(), "private remote error")
					case "overflow":
						_, _ = io.WriteString(channel, strings.Repeat("x", (1<<20)+1))
					case "wait":
						for range requests {
						}
						return
					}
					_, _ = channel.SendRequest("exit-status", false, xssh.Marshal(struct{ Status uint32 }{status}))
					return
				}
			}()
		}
	}()
	client, err := xssh.Dial("tcp", ln.Addr().String(), &xssh.ClientConfig{User: "fixture", HostKeyCallback: xssh.FixedHostKey(signer.PublicKey()), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}
func TestExecProtocolBoundaries(t *testing.T) {
	client := execClient(t)
	out, err := Exec(context.Background(), client, "normal")
	if err != nil || out != "Linux\n" {
		t.Fatalf("normal %q %v", out, err)
	}
	out, err = Exec(context.Background(), client, "failure")
	if err == nil || out != "" || strings.Contains(err.Error(), "private") {
		t.Fatal("remote stderr exposed")
	}
	if _, err = Exec(context.Background(), client, "overflow"); err == nil {
		t.Fatal("unbounded output")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err = Exec(ctx, client, "wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout %v", err)
	}
	if out, err = Exec(context.Background(), client, "normal"); err != nil || out != "Linux\n" {
		t.Fatal("timeout destroyed unrelated transport")
	}
}
