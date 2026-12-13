// Advanced session tests verify strict validation, encryption and write-only secret extraction.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"termdeck/internal/store"
	"termdeck/internal/vault"
	"testing"
)

func TestAdvancedValidation(t *testing.T) {
	for _, raw := range []string{`{"proxy":{"type":"ftp","host":"h","port":80}}`, `{"proxy":{"type":"http","host":"h","port":0}}`, `{"proxy":{"type":"http","host":"h","port":80,"secret":"tdfx7Km2Q"}}`, `{"jump":{"host":"h","port":22}}`, `{"loginScript":false}`, `{"loginScriptDelayMs":-1}`, `{"loginScriptDelayMs":1.5}`, `{"loginScriptDelayMs":10001}`, `{"logTranscript":"true"}`, `{"logTranscript":null}`, `{"x11":null}`, `{"x11":"true"}`, `{"x11":1}`, `{"proxy":[]}`, `{"jump":{"host":"h","port":22,"username":"u","port2":23}}`} {
		var opts map[string]any
		_ = json.Unmarshal([]byte(raw), &opts)
		s := valid()
		s.Options = opts
		if e := s.Validate(); !errors.Is(e, ErrInvalid) {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"x11":true}`, `{"x11":false}`, `{"proxy":{},"jump":null}`, `{"proxy":{"type":"socks5","host":"h","port":1080}}`, `{"jump":{"host":"h","username":"u"},"loginScript":"ping","loginScriptDelayMs":0,"logTranscript":true}`} {
		var opts map[string]any
		_ = json.Unmarshal([]byte(raw), &opts)
		s := valid()
		s.Options = opts
		if e := s.Validate(); e != nil {
			t.Errorf("rejected %s: %v", raw, e)
		}
	}
}
func TestAdvancedSecretsVaultRoundtrip(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, e := store.Open(filepath.Join(dir, "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	v := vault.New(filepath.Join(dir, "vault.key"))
	if e = v.Initialize("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	if e = v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	defer v.Lock()
	r := NewSQLiteRepo(st, v)
	s := valid()
	s.Options = map[string]any{"x11": true, "proxy": map[string]any{"type": "http", "host": "h", "port": 80, "password": "tdfx7Km2Q"}, "jump": map[string]any{"host": "j", "username": "u", "password": "tdfx7Km2Q", "privateKey": "tdfx7Km2Q"}}
	got, e := r.CreateWithCredential(ctx, Input{Session: s})
	if e != nil {
		t.Fatal(e)
	}
	if got.Options["x11"] != true {
		t.Fatal("X11 option not returned")
	}
	readBack, err := r.Get(ctx, got.ID)
	if err != nil || readBack.Options["x11"] != true {
		t.Fatal("X11 option not persisted", err)
	}
	if !got.HasProxyPassword || !got.HasJumpPassword {
		t.Fatal("metadata absent")
	}
	raw, _ := json.Marshal(got)
	if strings.Contains(string(raw), "tdfx7Km2Q") {
		t.Fatal("DTO secret leak")
	}
	var persisted string
	if e = st.DB().QueryRow(`SELECT options_json FROM sessions WHERE id=?`, got.ID).Scan(&persisted); e != nil || strings.Contains(persisted, "tdfx7Km2Q") {
		t.Fatal("options leak")
	}
	c, e := r.Credentials(ctx, got.ID)
	if e != nil || c.JumpPrivateKey == nil || *c.JumpPrivateKey != "tdfx7Km2Q" {
		t.Fatal("vault lost jump key", e)
	}
	if _, ok := s.Options["jump"].(map[string]any)["password"]; !ok {
		t.Fatal("caller map mutated")
	}
	got.Options["jump"].(map[string]any)["password"] = ""
	got.Options["jump"].(map[string]any)["privateKey"] = ""
	got, e = r.UpdateWithCredential(ctx, got.ID, Input{Session: got})
	if e != nil || got.HasJumpPassword {
		t.Fatal("clear failed", e)
	}
	c, e = r.Credentials(ctx, got.ID)
	if e != nil || *c.JumpPrivateKey != "" {
		t.Fatal("key not cleared")
	}
	v.Lock()
	s.Name = "locked"
	if _, e = r.CreateWithCredential(ctx, Input{Session: s}); !errors.Is(e, vault.ErrLocked) {
		t.Fatal("plaintext fallback", e)
	}
}

func TestAdvancedOptionsAcceptsDisabledProxyStubFromBackup(t *testing.T) {
	// Exported backups carry an empty disabled proxy stub with string port; restore must accept it.
	options := map[string]any{
		"proxy": map[string]any{"enabled": false, "host": "", "port": "", "type": "http", "user": ""},
	}
	a, err := AdvancedOptions(options)
	if err != nil {
		t.Fatalf("disabled proxy stub rejected: %v", err)
	}
	if a.Proxy == nil || a.Proxy.Enabled || a.Proxy.Port != 0 {
		t.Fatalf("unexpected proxy: %+v", a.Proxy)
	}
	if _, ok := options["proxy"].(map[string]any)["port"].(string); !ok {
		t.Fatal("caller options must not be mutated")
	}
	enabled := map[string]any{"proxy": map[string]any{"enabled": true, "host": "", "port": "1080", "type": "socks5", "user": ""}}
	if _, err := AdvancedOptions(enabled); err == nil {
		t.Fatal("enabled proxy without host must be rejected")
	}
}

func TestBackupRestoreRoundTripAcceptsExportedProxy(t *testing.T) {
	s := Session{Name: "restore-check", Host: "127.0.0.1", Port: 22, User: "u", AuthType: AuthPassword,
		Options: map[string]any{"proxy": map[string]any{"enabled": false, "host": "", "port": "", "type": "http", "user": ""}, "x11": false}}
	if err := prepareImported(&s); err != nil {
		t.Fatalf("prepareImported: %v", err)
	}
}
