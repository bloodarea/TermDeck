// Proxy tests use real loopback HTTP CONNECT/SOCKS5 handshakes and reject unsupported responses.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package ssh

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"termdeck/internal/session"
	"testing"
	"time"
)

func startProxy(t *testing.T, kind string, auth bool) (*session.Endpoint, *atomic.Int32) {
	t.Helper()
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = ln.Close() })
	count := new(atomic.Int32)
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(10 * time.Second))
				r := bufio.NewReader(c)
				var address string
				if kind == "http" {
					req, e := http.ReadRequest(r)
					if e != nil || req.Method != "CONNECT" {
						return
					}
					if auth && req.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("u:tdfx7Km2Q")) {
						_, _ = io.WriteString(c, "HTTP/1.1 407 Denied\r\nContent-Length: 0\r\n\r\n")
						return
					}
					address = req.Host
				} else {
					var head [2]byte
					if _, e = io.ReadFull(r, head[:]); e != nil || head[0] != 5 {
						return
					}
					methods := make([]byte, int(head[1]))
					if _, e = io.ReadFull(r, methods); e != nil {
						return
					}
					method := byte(0)
					if auth {
						method = 2
					}
					_, _ = c.Write([]byte{5, method})
					if auth {
						if _, e = io.ReadFull(r, head[:]); e != nil {
							return
						}
						user := make([]byte, int(head[1]))
						_, _ = io.ReadFull(r, user)
						n, _ := r.ReadByte()
						pass := make([]byte, int(n))
						_, _ = io.ReadFull(r, pass)
						if string(user) != "u" || string(pass) != "tdfx7Km2Q" {
							_, _ = c.Write([]byte{1, 1})
							return
						}
						_, _ = c.Write([]byte{1, 0})
					}
					header := make([]byte, 4)
					if _, e = io.ReadFull(r, header); e != nil {
						return
					}
					var host string
					switch header[3] {
					case 1:
						b := make([]byte, 4)
						_, _ = io.ReadFull(r, b)
						host = net.IP(b).String()
					case 4:
						b := make([]byte, 16)
						_, _ = io.ReadFull(r, b)
						host = net.IP(b).String()
					case 3:
						n, _ := r.ReadByte()
						b := make([]byte, int(n))
						_, _ = io.ReadFull(r, b)
						host = string(b)
					default:
						return
					}
					_, _ = io.ReadFull(r, head[:])
					address = net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(head[:]))))
				}
				remote, e := net.DialTimeout("tcp", address, 3*time.Second)
				if e != nil {
					return
				}
				defer remote.Close()
				count.Add(1)
				if kind == "http" {
					_, _ = io.WriteString(c, "HTTP/1.1 200 Connection Established\r\n\r\n")
				} else {
					_, _ = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0})
				}
				done := make(chan struct{})
				go func() { _, _ = io.Copy(remote, r); _ = remote.Close(); close(done) }()
				_, _ = io.Copy(c, remote)
				_ = c.Close()
				<-done
			}()
		}
	}()
	host, p, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(p)
	ep := &session.Endpoint{Type: kind, Host: host, Port: port}
	if auth {
		ep.Username = "u"
	}
	return ep, count
}
func TestProxyHandshakes(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	for _, kind := range []string{"http", "socks5"} {
		for _, auth := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s-auth-%t", kind, auth), func(t *testing.T) {
				ep, count := startProxy(t, kind, auth)
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				password := ""
				if auth {
					password = "tdfx7Km2Q"
				}
				c, e := proxyTunnel(ctx, ep, password, ln.Addr().String())
				if e != nil {
					t.Fatal(e)
				}
				defer c.Close()
				_, _ = c.Write([]byte("ping"))
				got := make([]byte, 4)
				if _, e = io.ReadFull(c, got); e != nil || string(got) != "ping" || count.Load() != 1 {
					t.Fatal("proxy did not carry stream", e)
				}
				if auth {
					_, e = proxyTunnel(ctx, ep, "incorrect", ln.Addr().String())
					if PublicError(e).Code != "proxy_failed" {
						t.Fatal("bad auth accepted")
					}
				}
			})
		}
	}
}
func TestProxyNoDirectFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, e := proxyTunnel(ctx, &session.Endpoint{Type: "socks5", Host: "127.0.0.1", Port: 1}, "tdfx7Km2Q", "127.0.0.1:2222")
	if PublicError(e).Code != "proxy_failed" {
		t.Fatal("missing proxy failure")
	}
}
