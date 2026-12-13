// Package serial opens real serial devices and validates explicitly supported line settings.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Never simulate successful device opens; absent ports must produce a readable error.
package serial

import (
	"context"
	"fmt"
	"io"
	"math"
	"strings"

	native "go.bug.st/serial"
	"termdeck/internal/transport"
)

type Options struct {
	Port string
	Mode native.Mode
}

func integer(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		if !math.IsNaN(n) && n == math.Trunc(n) && n >= 0 && n <= 115200 {
			return int(n), true
		}
	}
	return 0, false
}
func ParseOptions(options map[string]any) (Options, error) {
	o := Options{Mode: native.Mode{BaudRate: 115200, DataBits: 8, Parity: native.NoParity, StopBits: native.OneStopBit}}
	o.Port, _ = options["serialPort"].(string)
	if strings.TrimSpace(o.Port) == "" || strings.ContainsAny(o.Port, "\x00\r\n") {
		return o, fmt.Errorf("options.serialPort is required (for example COM3)")
	}
	if v, ok := options["baud"]; ok {
		baud, valid := integer(v)
		if !valid {
			return o, fmt.Errorf("options.baud must be an integer")
		}
		switch baud {
		case 9600, 19200, 38400, 57600, 115200:
			o.Mode.BaudRate = baud
		default:
			return o, fmt.Errorf("options.baud must be 9600/19200/38400/57600/115200")
		}
	}
	if v, ok := options["dataBits"]; ok {
		n, valid := integer(v)
		if !valid || n < 5 || n > 8 {
			return o, fmt.Errorf("options.dataBits must be 5..8")
		}
		o.Mode.DataBits = n
	}
	if v, ok := options["stopBits"]; ok {
		n, valid := integer(v)
		if !valid || (n != 1 && n != 2) {
			return o, fmt.Errorf("options.stopBits must be 1 or 2")
		}
		if n == 2 {
			o.Mode.StopBits = native.TwoStopBits
		}
	}
	if v, ok := options["parity"]; ok {
		switch v {
		case "none":
		case "odd":
			o.Mode.Parity = native.OddParity
		case "even":
			o.Mode.Parity = native.EvenParity
		default:
			return o, fmt.Errorf("options.parity must be none/odd/even")
		}
	}
	if v, ok := options["flowControl"]; ok && v != "none" {
		return o, fmt.Errorf("only options.flowControl=none is supported")
	}
	return o, nil
}

// Probe opens the actual device and releases it immediately; it never fabricates a peer.
func Probe(ctx context.Context, options map[string]any) error {
	o, err := ParseOptions(options)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	port, err := native.Open(o.Port, &o.Mode)
	if err != nil {
		return fmt.Errorf("serial port unavailable: check device presence, permissions and exclusive ownership: %w", err)
	}
	return port.Close()
}

func Open(ctx context.Context, options map[string]any, out io.Writer) (transport.Channel, error) {
	o, err := ParseOptions(options)
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	port, err := native.Open(o.Port, &o.Mode)
	if err != nil {
		return nil, fmt.Errorf("serial port unavailable: check device presence, permissions and exclusive ownership: %w", err)
	}
	return transport.NewStream(ctx, port, out, nil), nil
}
