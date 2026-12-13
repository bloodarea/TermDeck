// Protocol persistence tests exercise normalization, credentials and SSH backward compatibility.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package session

import (
	"context"
	"errors"
	"path/filepath"
	"termdeck/internal/store"
	"termdeck/internal/vault"
	"testing"
)

func TestProtocolLifecycle(t *testing.T) {
	ctx := context.Background()
	st, e := store.Open(filepath.Join(t.TempDir(), "db"))
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	v := vault.New(filepath.Join(t.TempDir(), "key"))
	if e = v.Initialize("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	if e = v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	r := NewSQLiteRepo(st, v)
	ssh, e := r.CreateWithCredential(ctx, Input{Session: valid(), Credential: &Credential{Password: ptr("tdfx7Km2Q")}})
	if e != nil || ssh.Protocol != "ssh" {
		t.Fatal(ssh.Protocol, e)
	}
	ssh.Protocol = "telnet"
	ssh.Port = 2323
	saved, e := r.UpdateWithCredential(ctx, ssh.ID, Input{Session: ssh})
	if e != nil || saved.HasPassword || saved.CredentialRef != "" || saved.AuthType != "" {
		t.Fatal("conversion retained credentials", e)
	}
	var count int
	if e = st.DB().QueryRow(`SELECT count(*) FROM vault_items`).Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
	for _, s := range []Session{{Name: "telnet", Protocol: "telnet", Host: "localhost", Port: 2323}, {Name: "serial", Protocol: "serial", Host: "discard", User: "discard", Options: map[string]any{"serialPort": "COM3", "baud": 9600}}, {Name: "local", Protocol: "local", Host: "discard", User: "discard", Options: map[string]any{"shell": "cmd.exe"}}} {
		saved, e = r.Create(ctx, s)
		if e != nil {
			t.Fatal(e)
		}
		got, e := r.Get(ctx, saved.ID)
		if e != nil || got.Protocol != s.Protocol {
			t.Fatal(got.Protocol, e)
		}
		if s.Protocol != "telnet" && (got.Host != "" || got.User != "") {
			t.Fatal("nonnetwork host/user retained")
		}
		if _, e = r.CreateWithCredential(ctx, Input{Session: s, Credential: &Credential{Password: ptr("tdfx7Km2Q")}}); !errors.Is(e, ErrInvalid) {
			t.Fatal("credentials accepted", e)
		}
	}
	for _, s := range []Session{{Name: "bad", Protocol: "ftp"}, {Name: "bad", Protocol: "telnet", Host: "h"}, {Name: "bad", Protocol: "serial"}, {Name: "bad", Protocol: "local", Options: map[string]any{"password": "tdfx7Km2Q"}}} {
		if _, e = r.Create(ctx, s); !errors.Is(e, ErrInvalid) {
			t.Fatal("invalid accepted", e)
		}
	}
}
