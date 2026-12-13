// Store tests validate migration, pragmas, restart persistence and audit redaction.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "termdeck.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000", "user_version": "3"} {
		var got string
		if err = s.DB().QueryRow("PRAGMA " + pragma).Scan(&got); err != nil || got != want {
			t.Fatalf("%s = %q, %v", pragma, got, err)
		}
	}
	var tables int
	if err = s.DB().QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('users','auth_sessions','sessions','vault_items','known_hosts','quick_commands','preferences','audit_log')`).Scan(&tables); err != nil || tables != 8 {
		t.Fatalf("tables %d: %v", tables, err)
	}
	if err = s.Audit(context.Background(), Audit{Actor: "test", Role: "admin", Action: "test", Detail: map[string]any{"password": "tdfx7Km2Q", "nested": map[string]any{"privateKey": "tdfx7Km2Q", "ok": true}}}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var raw string
	if err = s.DB().QueryRow(`SELECT detail_json FROM audit_log`).Scan(&raw); err != nil || strings.Contains(raw, "tdfx7Km2Q") || !strings.Contains(raw, "***") {
		t.Fatalf("redaction %s: %v", raw, err)
	}
	rows, err := s.Audits(context.Background(), 50)
	if err != nil || len(rows) != 1 || rows[0].Actor != "test" {
		t.Fatalf("reopen %+v: %v", rows, err)
	}
}
