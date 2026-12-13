// Serial tests validate parameters and prove unavailable devices never connect.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package serial

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestOptions(t *testing.T) {
	for _, baud := range []int{9600, 19200, 38400, 57600, 115200} {
		o, e := ParseOptions(map[string]any{"serialPort": "COM3", "baud": float64(baud)})
		if e != nil || o.Mode.BaudRate != baud || o.Mode.DataBits != 8 {
			t.Fatalf("baud %d: %v", baud, e)
		}
	}
	for _, m := range []map[string]any{nil, {"serialPort": "COM3", "baud": 12}, {"serialPort": "COM3", "baud": 9600.5}, {"serialPort": "COM3", "parity": "bad"}, {"serialPort": "COM3", "dataBits": 9}, {"serialPort": "COM3", "stopBits": 3}, {"serialPort": "COM3", "flowControl": "rtscts"}} {
		if _, e := ParseOptions(m); e == nil {
			t.Fatalf("invalid options accepted: %v", m)
		}
	}
}
func TestAbsentPort(t *testing.T) {
	if e := Probe(context.Background(), map[string]any{"serialPort": "COM_TERMDECK_NONEXISTENT"}); e == nil || !strings.Contains(e.Error(), "unavailable") {
		t.Fatal("probe must fail for unavailable device", e)
	}
	c, e := Open(context.Background(), map[string]any{"serialPort": "COM_TERMDECK_NONEXISTENT"}, io.Discard)
	if c != nil || e == nil || !strings.Contains(e.Error(), "unavailable") {
		t.Fatalf("missing port: %v %v", c, e)
	}
}
