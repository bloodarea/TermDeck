// Package telnet provides a bounded incremental IAC parser and TCP terminal adapter.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Negotiation bytes never reach terminal output; all TCP writes are serialized.
package telnet

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"termdeck/internal/transport"
)

const (
	iac    = 255
	will   = 251
	wont   = 252
	do     = 253
	dont   = 254
	sb     = 250
	se     = 240
	binary = 0
	echo   = 1
	sga    = 3
	naws   = 31
)

type client struct {
	net.Conn
	mu             sync.Mutex
	cols, rows     int
	local, remote  [256]bool
	state, command byte
	pending        []byte
}

func escape(p []byte) []byte {
	b := make([]byte, 0, len(p))
	for _, c := range p {
		b = append(b, c)
		if c == iac {
			b = append(b, c)
		}
	}
	return b
}
func (c *client) send(p []byte) error {
	for len(p) > 0 {
		n, err := c.Conn.Write(p)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		p = p[n:]
	}
	return nil
}
func (c *client) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.send(escape(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}
func (c *client) size() error {
	p := escape([]byte{byte(c.cols >> 8), byte(c.cols), byte(c.rows >> 8), byte(c.rows)})
	b := append([]byte{iac, sb, naws}, p...)
	return c.send(append(b, iac, se))
}
func (c *client) resize(cols, rows int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cols, c.rows = cols, rows
	if c.local[naws] {
		return c.size()
	}
	return nil
}
func (c *client) negotiate(cmd, opt byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch cmd {
	case do:
		accept := opt == binary || opt == sga || opt == naws
		if accept {
			if !c.local[opt] {
				c.local[opt] = true
				if err := c.send([]byte{iac, will, opt}); err != nil {
					return err
				}
				if opt == naws {
					return c.size()
				}
			}
		} else {
			return c.send([]byte{iac, wont, opt})
		}
	case dont:
		if c.local[opt] {
			c.local[opt] = false
			return c.send([]byte{iac, wont, opt})
		}
	case will:
		accept := opt == binary || opt == echo || opt == sga
		if accept {
			if !c.remote[opt] {
				c.remote[opt] = true
				return c.send([]byte{iac, do, opt})
			}
		} else {
			return c.send([]byte{iac, dont, opt})
		}
	case wont:
		if c.remote[opt] {
			c.remote[opt] = false
			return c.send([]byte{iac, dont, opt})
		}
	}
	return nil
}
func (c *client) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(c.pending) == 0 {
		buf := make([]byte, 4096)
		n, err := c.Conn.Read(buf)
		for _, b := range buf[:n] {
			switch c.state {
			case 0:
				if b == iac {
					c.state = 1
				} else {
					c.pending = append(c.pending, b)
				}
			case 1:
				switch b {
				case iac:
					c.pending = append(c.pending, b)
					c.state = 0
				case do, dont, will, wont:
					c.command = b
					c.state = 2
				case sb:
					c.state = 3
				default:
					c.state = 0
				}
			case 2:
				c.state = 0
				if e := c.negotiate(c.command, b); e != nil {
					return 0, e
				}
			case 3:
				if b == iac {
					c.state = 4
				}
			case 4:
				if b == se {
					c.state = 0
				} else {
					c.state = 3
				}
			}
		}
		if len(c.pending) > 0 {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}
func Open(ctx context.Context, host string, port, cols, rows int, out io.Writer) (transport.Channel, error) {
	conn, err := (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf("Telnet TCP connection failed: %w", err)
	}
	c := &client{Conn: conn, cols: cols, rows: rows}
	return transport.NewStream(ctx, c, out, c.resize), nil
}
