// Tests privacy-rule persistence, validation, migrations, and audit safety.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：assertions and test failures must not print raw rule patterns.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactionRuleCRUDAndPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rules.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	in := RedactionRuleInput{Name: "private marker", Kind: "PRIVATE", Type: "word", Pattern: "marker-value", CaseInsensitive: true, WholeWord: true, Action: "mask", Enabled: true, SortOrder: 7}
	created, err := s.SaveRedactionRule(ctx, "", in, Audit{Actor: "operator", Role: "admin", RemoteAddr: "local", Detail: map[string]any{"pattern": in.Pattern}})
	if err != nil {
		t.Fatal("create failed")
	}
	if created.ID == "" || created.Name != in.Name || created.Pattern != in.Pattern || created.CreatedAt == "" || created.UpdatedAt == "" {
		t.Fatal("created rule fields mismatch")
	}
	if _, err := s.SaveRedactionRule(ctx, "missing-rule", in); !errors.Is(err, ErrRedactionRuleNotFound) {
		t.Fatal("update of missing rule should return not-found")
	}
	updatedInput := in
	updatedInput.Name = "updated marker"
	updatedInput.SortOrder = 2
	updated, err := s.SaveRedactionRule(ctx, created.ID, updatedInput)
	if err != nil {
		t.Fatal("update failed")
	}
	if updated.CreatedAt != created.CreatedAt || updated.UpdatedAt == created.UpdatedAt {
		t.Fatal("update timestamps incorrect")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.ListRedactionRules(ctx)
	if err != nil || len(got) != 1 || got[0] != updated {
		t.Fatal("reopened rule did not persist")
	}
	if rule := got[0].ScannerRule(); rule.Pattern != in.Pattern || rule.Action < 0 {
		t.Fatal("scanner conversion mismatch")
	}
	if err := s.DeleteRedactionRule(ctx, created.ID); err != nil {
		t.Fatal("delete failed")
	}
	if _, err := s.ListRedactionRules(ctx); err != nil {
		t.Fatal(err)
	} else if list, _ := s.ListRedactionRules(ctx); len(list) != 0 {
		t.Fatal("deleted rule remains")
	}
	if err := s.DeleteRedactionRule(ctx, created.ID); !errors.Is(err, ErrRedactionRuleNotFound) {
		t.Fatal("missing delete should return not-found")
	}
}

func TestRedactionRuleValidationAndLimit(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for i := 0; i < 32; i++ {
		in := RedactionRuleInput{Name: "rule", Kind: "CUSTOM", Type: "word", Pattern: "marker", Action: "mask", Enabled: false}
		if _, err := s.SaveRedactionRule(ctx, "", in); err != nil {
			t.Fatalf("accepted rule %d failed", i)
		}
	}
	if _, err := s.SaveRedactionRule(ctx, "", RedactionRuleInput{Name: "rule", Kind: "CUSTOM", Type: "word", Pattern: "another", Action: "mask", Enabled: false}); !errors.Is(err, ErrInvalidRedactionRule) {
		t.Fatal("33rd disabled rule should be rejected")
	}
	invalid := []RedactionRuleInput{
		{Name: "", Kind: "CUSTOM", Type: "word", Pattern: "valid", Action: "mask"},
		{Name: strings.Repeat("x", 65), Kind: "CUSTOM", Type: "word", Pattern: "valid", Action: "mask"},
		{Name: "name", Kind: "bad-kind", Type: "word", Pattern: "valid", Action: "mask"},
		{Name: "name", Kind: "CUSTOM", Type: "unknown", Pattern: "valid", Action: "mask"},
		{Name: "name", Kind: "CUSTOM", Type: "word", Pattern: "valid", Action: "unknown"},
		{Name: "name", Kind: "CUSTOM", Type: "regex", Pattern: "(", Action: "mask"},
		{Name: "name", Kind: "CUSTOM", Type: "word", Pattern: "x", Action: "mask"},
	}
	for _, in := range invalid {
		if _, err := s.SaveRedactionRule(ctx, "", in); !errors.Is(err, ErrInvalidRedactionRule) {
			t.Fatal("invalid rule was not rejected")
		}
		if err != nil && strings.Contains(err.Error(), in.Pattern) {
			t.Fatal("validation error exposed pattern")
		}
	}
	unicodeName := RedactionRuleInput{Name: strings.Repeat("界", 64), Kind: "CUSTOM", Type: "word", Pattern: "marker", Action: "mask"}
	existing, err := s.ListRedactionRules(ctx)
	if err != nil || len(existing) != 32 {
		t.Fatal("expected 32 stored rules")
	}
	if _, err := s.SaveRedactionRule(ctx, existing[0].ID, unicodeName); err != nil {
		t.Fatal("64-rune name rejected")
	}
}

func TestRedactionRuleAuditMetadataAndRollback(t *testing.T) {
	ctx := context.Background()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	in := RedactionRuleInput{Name: "audited rule", Kind: "AUDIT", Type: "word", Pattern: "highly-private-test-pattern", Action: "mask", Enabled: true}
	created, err := s.SaveRedactionRule(ctx, "", in, Audit{Actor: "admin-1", Role: "admin", RemoteAddr: "127.0.0.1", Action: "caller.action", Detail: map[string]any{"pattern": in.Pattern}})
	if err != nil {
		t.Fatal("save failed")
	}
	var action, raw string
	if err := s.DB().QueryRow(`SELECT action,detail_json FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&action, &raw); err != nil {
		t.Fatal(err)
	}
	var detail map[string]any
	if err := json.Unmarshal([]byte(raw), &detail); err != nil {
		t.Fatal(err)
	}
	if action != "privacy.rule.create" || detail["id"] != created.ID || detail["name"] != in.Name || detail["kind"] != in.Kind || detail["type"] != in.Type || strings.Contains(raw, in.Pattern) {
		t.Fatal("audit action or safe metadata mismatch")
	}

	if _, err := s.DB().Exec(`CREATE TRIGGER reject_rule_audit BEFORE INSERT ON audit_log WHEN NEW.action LIKE 'privacy.rule.%' BEGIN SELECT RAISE(ABORT,'audit refused'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveRedactionRule(ctx, "", in); err == nil {
		t.Fatal("expected audit insertion failure")
	}
	var count int
	if err := s.DB().QueryRow(`SELECT count(*) FROM redaction_rules`).Scan(&count); err != nil || count != 1 {
		t.Fatal("rule write was not rolled back")
	}
	if err := s.DeleteRedactionRule(ctx, created.ID); err == nil {
		t.Fatal("delete should also roll back on audit failure")
	}
	if err := s.DB().QueryRow(`SELECT count(*) FROM redaction_rules WHERE id=?`, created.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("delete write was not rolled back")
	}
}

func TestRedactionRuleMigrationV1AndV3PreservesSessions(t *testing.T) {
	for _, version := range []int{1, 3} {
		t.Run(string(rune('0'+version)), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "legacy.db")
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			if version == 1 {
				_, err = db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,name TEXT NOT NULL,host TEXT NOT NULL,port INTEGER NOT NULL,user TEXT NOT NULL,auth_type TEXT NOT NULL,group_name TEXT NOT NULL DEFAULT '',sort_order INTEGER NOT NULL DEFAULT 0); INSERT INTO sessions(id,name,host,port,user,auth_type) VALUES('legacy','saved','host',22,'user','password'); PRAGMA user_version=1;`)
			} else {
				// Seed the v3 table layout from a fresh database, then remove the v4 table.
				_ = db.Close()
				seed, openErr := Open(path)
				if openErr != nil {
					t.Fatal(openErr)
				}
				_, err = seed.DB().Exec(`INSERT INTO sessions(id,name,host,port,user,auth_type,created_at,updated_at) VALUES('legacy','saved','host',22,'user','password','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z'); DROP TABLE redaction_rules; PRAGMA user_version=3;`)
				if closeErr := seed.Close(); closeErr != nil {
					t.Fatal(closeErr)
				}
				db = nil
			}
			if err != nil {
				t.Fatal(err)
			}
			if db != nil {
				_ = db.Close()
			}
			st, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			var gotVersion int
			if err := st.DB().QueryRow(`PRAGMA user_version`).Scan(&gotVersion); err != nil || gotVersion < 4 {
				t.Fatal("privacy migration did not advance schema version")
			}
			var name string
			if err := st.DB().QueryRow(`SELECT name FROM sessions WHERE id='legacy'`).Scan(&name); err != nil || name != "saved" {
				t.Fatal("legacy session row not preserved")
			}
			var tableCount int
			if err := st.DB().QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='redaction_rules'`).Scan(&tableCount); err != nil || tableCount != 1 {
				t.Fatal("redaction rules table missing")
			}
		})
	}
}
