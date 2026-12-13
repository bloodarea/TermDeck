// Store tests validate migration, pragmas, restart persistence and audit redaction.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOpenAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "termdeck.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for pragma, want := range map[string]string{"journal_mode": "wal", "foreign_keys": "1", "busy_timeout": "5000", "user_version": "4"} {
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
		t.Fatalf("audit detail redaction failed: %v", err)
	}
	rows, err := s.Audits(context.Background(), 50)
	if err != nil || len(rows) != 1 || rows[0].Actor != "test" {
		t.Fatalf("reopen %+v: %v", rows, err)
	}
}

func TestRedactSensitiveFieldNames(t *testing.T) {
	keys := []string{
		"authorization", "cookie", "set-cookie", "setcookie", "api_key", "api-key", "apikey",
		"private_key", "privatekey", "credential", "access_key", "refresh_token", "client_secret",
		"id_token", "secret_key", "signing_key", "session_key", "bearer",
	}
	input := make(map[string]any, len(keys))
	for _, key := range keys {
		input[key] = "safe test value"
		input[strings.ToUpper("nested_"+key)] = "safe test value"
	}
	got := Redact(input).(map[string]any)
	for key := range input {
		if got[key] != "***" {
			t.Errorf("field %q was not masked", key)
		}
	}
}

func TestRedactNestedCredentialValues(t *testing.T) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"fake-audit-test"}`))
	input := map[string]any{
		"request_id": "req-20261213-001",
		"nested": map[string]any{
			"items": []any{
				"ghp_" + strings.Repeat("A", 36),
				header + "." + payload + "." + strings.Repeat("A", 43),
				"AKIA" + strings.Repeat("A", 16),
				"Bearer exampleCredentialValue123",
				42, true, nil,
			},
		},
	}
	got := Redact(input).(map[string]any)
	nested := got["nested"].(map[string]any)
	items := nested["items"].([]any)
	for i := 0; i < 4; i++ {
		want := "***"
		if i == 3 {
			want = "Bearer ***"
		}
		if items[i] != want {
			t.Errorf("credential string at index %d was not masked", i)
		}
	}
	if items[4] != 42 || items[5] != true || items[6] != nil {
		t.Errorf("non-string values changed: %#v", items[4:])
	}
	if got["request_id"] != "req-20261213-001" {
		t.Errorf("request ID changed: %#v", got["request_id"])
	}
}

func TestRedactPreservesNonSensitiveIdentifiersAndStatistics(t *testing.T) {
	input := map[string]any{
		"requestId": "req-20261213-001", "port": 2222, "elapsedMs": 12,
		"token_count": 5, "max_tokens": 100, "sha": strings.Repeat("a", 40), "id": strings.Repeat("b", 32),
		"trace_id": strings.Repeat("c", 32), "session": strings.Repeat("d", 32),
		"path":      "/sessions/12345/logs/20261213T214600Z",
		"tokenizer": "standard", "token_usage": 12, "token_limit": 100,
		"tokenCount": 5, "TOKEN_COUNT": 5, "maxTokens": 100,
		"at": "2026-12-13T21:46:00Z", "timestamp": int64(1797169560),
	}
	got := Redact(input)
	if !reflect.DeepEqual(got, input) {
		t.Errorf("non-sensitive audit fields changed: %#v", got)
	}
}

func TestRedactIsIdempotent(t *testing.T) {
	input := map[string]any{
		"message": "Bearer exampleCredentialValue123", "apiKey": "safe",
		"already_masked": "***", "placeholder": "example-password-1234`", "short": "{{",
		"items": []any{"ghp_" + strings.Repeat("A", 36), map[string]any{"Cookie": "safe"}},
	}
	once := Redact(input)
	twice := Redact(once)
	if !reflect.DeepEqual(once, twice) {
		t.Error("redaction is not idempotent")
	}
	got := once.(map[string]any)
	if got["already_masked"] != "***" || got["placeholder"] != input["placeholder"] || got["short"] != "{{" {
		t.Error("redacted values or placeholders changed")
	}
}

func TestWriteAuditScansNestedStrings(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	input := map[string]any{"entries": []any{map[string]any{
		"message": "ghp_" + strings.Repeat("A", 36), "request_id": strings.Repeat("d", 32), "port": 2222,
	}}}
	if err := WriteAudit(context.Background(), s.DB(), Audit{Action: "test", Detail: input}); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err := s.DB().QueryRow(`SELECT detail_json FROM audit_log`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	entry := got["entries"].([]any)[0].(map[string]any)
	if entry["message"] != "***" {
		t.Error("persisted audit detail contains an unmasked credential")
	}
	if entry["request_id"] != strings.Repeat("d", 32) || entry["port"] != float64(2222) {
		t.Error("persisted audit detail changed non-sensitive values")
	}
}
