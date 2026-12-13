// SOCKS5 accepts unauthenticated CONNECT requests without resolving domains locally.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Negotiation is bounded; unsupported authentication, commands and address types fail closed.
package ssh

import (
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

func socks5Reply(c net.Conn, code byte) error {
	_, e := c.Write([]byte{5, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return e
}

func socks5Target(c net.Conn, username, password string) (string, error) {
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	defer c.SetDeadline(time.Time{})
	invalid := errors.New("invalid SOCKS5 request")
	var head [2]byte
	if _, e := io.ReadFull(c, head[:]); e != nil {
		return "", e
	}
	if head[0] != 5 || head[1] == 0 {
		return "", invalid
	}
	methods := make([]byte, int(head[1]))
	if _, e := io.ReadFull(c, methods); e != nil {
		return "", e
	}
	noAuth, userPass := false, false
	for _, method := range methods {
		if method == 0 {
			noAuth = true
		}
		if method == 2 {
			userPass = true
		}
	}
	selected := byte(0)
	if username != "" {
		if !userPass {
			_, _ = c.Write([]byte{5, 255})
			return "", invalid
		}
		selected = 2
	} else if !noAuth {
		_, _ = c.Write([]byte{5, 255})
		return "", invalid
	}
	if _, e := c.Write([]byte{5, selected}); e != nil {
		return "", e
	}
	if selected == 2 {
		var authHead [2]byte
		if _, e := io.ReadFull(c, authHead[:]); e != nil {
			return "", e
		}
		if authHead[0] != 1 || authHead[1] == 0 {
			_, _ = c.Write([]byte{1, 1})
			return "", invalid
		}
		user := make([]byte, int(authHead[1]))
		if _, e := io.ReadFull(c, user); e != nil {
			return "", e
		}
		var passLength [1]byte
		if _, e := io.ReadFull(c, passLength[:]); e != nil {
			return "", e
		}
		pass := make([]byte, int(passLength[0]))
		if _, e := io.ReadFull(c, pass); e != nil {
			return "", e
		}
		valid := subtle.ConstantTimeCompare(user, []byte(username)) & subtle.ConstantTimeCompare(pass, []byte(password))
		if valid != 1 {
			_, _ = c.Write([]byte{1, 1})
			return "", invalid
		}
		if _, e := c.Write([]byte{1, 0}); e != nil {
			return "", e
		}
	}
	var req [4]byte
	if _, e := io.ReadFull(c, req[:]); e != nil {
		return "", e
	}
	if req[0] != 5 || req[2] != 0 {
		_ = socks5Reply(c, 1)
		return "", invalid
	}
	if req[1] != 1 {
		_ = socks5Reply(c, 7)
		return "", invalid
	}
	var host string
	switch req[3] {
	case 1, 4:
		size := 4
		if req[3] == 4 {
			size = 16
		}
		ip := make([]byte, size)
		if _, e := io.ReadFull(c, ip); e != nil {
			return "", e
		}
		host = net.IP(ip).String()
	case 3:
		var length [1]byte
		if _, e := io.ReadFull(c, length[:]); e != nil {
			return "", e
		}
		if length[0] == 0 {
			_ = socks5Reply(c, 8)
			return "", invalid
		}
		domain := make([]byte, int(length[0]))
		if _, e := io.ReadFull(c, domain); e != nil {
			return "", e
		}
		host = string(domain)
		if strings.ContainsAny(host, "\x00\r\n") {
			_ = socks5Reply(c, 8)
			return "", invalid
		}
	default:
		_ = socks5Reply(c, 8)
		return "", invalid
	}
	var port [2]byte
	if _, e := io.ReadFull(c, port[:]); e != nil {
		return "", e
	}
	p := binary.BigEndian.Uint16(port[:])
	if p == 0 {
		_ = socks5Reply(c, 1)
		return "", invalid
	}
	return net.JoinHostPort(host, strconv.Itoa(int(p))), nil
}
