// Transport chaining establishes a proxy tunnel and verified SSH jump before the target handshake.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Proxy errors never fall back to direct dialing; untrusted jump keys never receive credentials.
package ssh

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	xssh "golang.org/x/crypto/ssh"
	"termdeck/internal/session"
	"termdeck/internal/store"
)

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) { return c.r.Read(p) }
func proxyTunnel(ctx context.Context, ep *session.Endpoint, password, address string) (net.Conn, error) {
	fail := func() (net.Conn, error) {
		return nil, &Error{Code: "proxy_failed", Message: "代理连接或隧道握手失败，请检查地址与认证"}
	}
	c, e := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ep.Host, strconv.Itoa(ep.Port)))
	if e != nil {
		return fail()
	}
	success := false
	defer func() {
		if !success {
			_ = c.Close()
		}
	}()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	rawConn := c
	stop := context.AfterFunc(ctx, func() { _ = rawConn.Close() })
	defer stop()
	switch ep.Type {
	case "http":
		if strings.ContainsAny(address, "\r\n") {
			return fail()
		}
		auth := ""
		if ep.Username != "" || password != "" {
			auth = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(ep.Username+":"+password)) + "\r\n"
		}
		if _, e = io.WriteString(c, "CONNECT "+address+" HTTP/1.1\r\nHost: "+address+"\r\n"+auth+"\r\n"); e != nil {
			return fail()
		}
		reader := bufio.NewReaderSize(io.LimitReader(c, 32768), 4096)
		// Parse bounded headers without retaining any proxy response body or diagnostic text.
		response, e := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
		if e != nil || response.StatusCode != 200 {
			return fail()
		}
		// The header limiter must not limit tunneled SSH bytes.
		buffered := make([]byte, reader.Buffered())
		_, _ = io.ReadFull(reader, buffered)
		c = &bufferedConn{Conn: c, r: bufio.NewReader(io.MultiReader(strings.NewReader(string(buffered)), c))}
	case "socks5":
		methods := []byte{0}
		if ep.Username != "" || password != "" {
			methods = []byte{2}
		}
		if _, e = c.Write(append([]byte{5, byte(len(methods))}, methods...)); e != nil {
			return fail()
		}
		reply := make([]byte, 2)
		if _, e = io.ReadFull(c, reply); e != nil || reply[0] != 5 {
			return fail()
		}
		if reply[1] == 2 && methods[0] == 2 {
			if len(ep.Username) > 255 || len(password) > 255 {
				return fail()
			}
			payload := append([]byte{1, byte(len(ep.Username))}, []byte(ep.Username)...)
			payload = append(payload, byte(len(password)))
			payload = append(payload, []byte(password)...)
			if _, e = c.Write(payload); e != nil {
				return fail()
			}
			if _, e = io.ReadFull(c, reply); e != nil || reply[0] != 1 || reply[1] != 0 {
				return fail()
			}
		} else if reply[1] != methods[0] {
			return fail()
		}
		host, p, e := net.SplitHostPort(address)
		if e != nil || len(host) > 255 {
			return fail()
		}
		port, e := strconv.Atoi(p)
		if e != nil {
			return fail()
		}
		request := []byte{5, 1, 0}
		if ip := net.ParseIP(host); ip != nil {
			if v4 := ip.To4(); v4 != nil {
				request = append(request, 1)
				request = append(request, v4...)
			} else {
				request = append(request, 4)
				request = append(request, ip.To16()...)
			}
		} else {
			request = append(request, 3, byte(len(host)))
			request = append(request, []byte(host)...)
		}
		request = binary.BigEndian.AppendUint16(request, uint16(port))
		if _, e = c.Write(request); e != nil {
			return fail()
		}
		header := make([]byte, 4)
		if _, e = io.ReadFull(c, header); e != nil || header[0] != 5 || header[1] != 0 || header[2] != 0 {
			return fail()
		}
		size := 0
		switch header[3] {
		case 1:
			size = 4
		case 4:
			size = 16
		case 3:
			var b [1]byte
			if _, e = io.ReadFull(c, b[:]); e != nil {
				return fail()
			}
			size = int(b[0])
		default:
			return fail()
		}
		if _, e = io.CopyN(io.Discard, c, int64(size+2)); e != nil {
			return fail()
		}
	default:
		return fail()
	}
	if ctx.Err() != nil {
		return fail()
	}
	success = true
	return c, nil
}

// parentConn closes the jump transport exactly when the target SSH transport is closed.
type parentConn struct {
	net.Conn
	parent *xssh.Client
	once   sync.Once
}

func (c *parentConn) Close() error {
	e := c.Conn.Close()
	c.once.Do(func() { _ = c.parent.Close() })
	return e
}
func (h *Hub) chain(ctx context.Context, s session.Session, c session.Credential, timeout time.Duration) (net.Conn, error) {
	a, e := session.AdvancedOptions(s.Options)
	if e != nil {
		return nil, e
	}
	endpoint := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	if a.Jump != nil {
		endpoint = net.JoinHostPort(a.Jump.Host, strconv.Itoa(a.Jump.Port))
	}
	var transport net.Conn
	if a.Proxy != nil {
		transport, e = proxyTunnel(ctx, a.Proxy, value(c.ProxyPassword), endpoint)
	} else {
		transport, e = (&net.Dialer{}).DialContext(ctx, "tcp", endpoint)
	}
	if e != nil {
		if a.Jump != nil && a.Proxy == nil {
			return nil, &Error{Code: "jump_failed", Message: "跳板 TCP 连接失败"}
		}
		return nil, e
	}
	if a.Jump == nil {
		return transport, nil
	}
	fail := func() (net.Conn, error) {
		_ = transport.Close()
		return nil, &Error{Code: "jump_failed", Message: "跳板认证或目标转发失败"}
	}
	jump := session.Session{Host: a.Jump.Host, Port: a.Jump.Port, User: a.Jump.Username, AuthType: session.AuthPassword}
	jc := session.Credential{Password: c.JumpPassword}
	if value(c.JumpPrivateKey) != "" {
		jump.AuthType = session.AuthPrivateKey
		jc.PrivateKey = c.JumpPrivateKey
	}
	methods, e := authMethods(jump, jc)
	if e != nil {
		return fail()
	}
	if d, ok := ctx.Deadline(); ok {
		_ = transport.SetDeadline(d)
	}
	stop := context.AfterFunc(ctx, func() { _ = transport.Close() })
	defer stop()
	var observed store.KnownHost
	cc, ch, req, e := xssh.NewClientConn(transport, endpoint, &xssh.ClientConfig{User: jump.User, Auth: methods, HostKeyCallback: h.callback(ctx, jump, &observed), Timeout: timeout})
	if e != nil {
		var public *Error
		if errors.As(e, &public) && (public.Code == "hostkey_unknown" || public.Code == "hostkey_changed") {
			_ = transport.Close()
			return nil, public
		}
		return fail()
	}
	parent := xssh.NewClient(cc, ch, req)
	_ = transport.SetDeadline(time.Time{})
	stopParent := context.AfterFunc(ctx, func() { _ = parent.Close() })
	defer stopParent()
	dest, e := parent.DialContext(ctx, "tcp", net.JoinHostPort(s.Host, strconv.Itoa(s.Port)))
	if e != nil {
		_ = parent.Close()
		return fail()
	}
	if ctx.Err() != nil {
		_ = dest.Close()
		_ = parent.Close()
		return fail()
	}
	return &parentConn{Conn: dest, parent: parent}, nil
}
