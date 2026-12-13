// Protocol dispatch resolves authorized session configuration before opening any transport.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Non-SSH channels must never request or decrypt SSH credentials.
package terminal

import (
	"context"
	"io"

	"termdeck/internal/localterm"
	"termdeck/internal/serial"
	"termdeck/internal/session"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/telnet"
)

type SessionReader interface {
	Get(context.Context, string) (session.Session, error)
}

func ProtocolFactory(repo SessionReader, ssh Factory) Factory {
	return func(ctx context.Context, id string, cols, rows int, out io.Writer) (Channel, error) {
		s, err := repo.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		var c Channel
		switch s.Protocol {
		case "", "ssh":
			return ssh(ctx, id, cols, rows, out)
		case "telnet":
			c, err = telnet.Open(ctx, s.Host, s.Port, cols, rows, out)
		case "serial":
			c, err = serial.Open(ctx, s.Options, out)
		case "local":
			c, err = localterm.Open(ctx, s.Options, cols, rows, out)
		default:
			return nil, session.ErrInvalid
		}
		if err != nil {
			return nil, &sshhub.Error{Code: "connect_failed", Message: err.Error()}
		}
		return c, nil
	}
}
