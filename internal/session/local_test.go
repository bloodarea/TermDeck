// 本地会话校验：不要求主机/端口/用户，但 shell 与 cwd 必须是字符串且不得夹带凭据。
package session

import (
	"errors"
	"testing"
)

func TestLocalSessionValidation(t *testing.T) {
	valid := Session{Name: "本地终端", Protocol: "local", Options: map[string]any{"shell": "cmd", "cwd": `C:\`}}
	if err := valid.Validate(); err != nil {
		t.Fatalf("本地会话不应要求 host/port/user：%v", err)
	}
	if err := (Session{Name: "本地终端", Protocol: "local"}).Validate(); err != nil {
		t.Fatalf("本地会话 options 可省略：%v", err)
	}
	for _, options := range []map[string]any{{"shell": 1}, {"cwd": true}, {"token": "x"}} {
		s := Session{Name: "本地终端", Protocol: "local", Options: options}
		if err := s.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("options=%v 应被拒绝，实际 %v", options, err)
		}
	}
}
