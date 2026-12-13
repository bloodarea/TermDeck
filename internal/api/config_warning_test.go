package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"termdeck/internal/session"
)

func TestSavedConfigurationWarningsPreserveSource(t *testing.T) {
	s, ts, repo, _, admin, _ := apiFixture(t)

	fakeGitHubToken := "gh" + "p_" + "FAKE12345678901234567890123456789012"
	commandText := "echo " + fakeGitHubToken + " && API_KEY=" + "fake-key-value"
	created := request(t, ts, admin, "POST", "/api/quick-commands", map[string]any{
		"name": "warning test", "command": commandText,
	}, 201)
	command := created["command"].(map[string]any)
	commandID := command["id"].(string)
	warnings := command["warnings"].([]any)
	if !hasWarning(warnings, "command", "github_token") || !hasWarning(warnings, "command", "credential_assignment") {
		t.Fatal("quick command warning categories missing")
	}
	listed := request(t, ts, admin, "GET", "/api/quick-commands", nil, 200)["commands"].([]any)
	found := false
	for _, item := range listed {
		got := item.(map[string]any)
		if got["id"] == commandID {
			found = got["command"] == commandText
		}
	}
	if !found {
		t.Fatal("quick command content changed after save")
	}
	var auditDetail string
	if err := s.st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE action='quick_command.create' ORDER BY id DESC LIMIT 1`).Scan(&auditDetail); err != nil {
		t.Fatal("quick command audit missing")
	}
	if strings.Contains(auditDetail, "FAKE123") || strings.Contains(auditDetail, "fake-key-value") || !strings.Contains(auditDetail, `"kind":"github_token"`) || !strings.Contains(auditDetail, `"kind":"credential_assignment"`) || !strings.Contains(auditDetail, `"count":1`) {
		t.Fatal("quick command audit did not contain count-only warnings")
	}

	fakeJWT := "eyJ" + "hbGciOiJub25lIn0." + "eyJ" + "zdWIiOiJ4In0." + "signaturelong"
	loginScript := "pass" + "word=" + "fake-script-value\necho " + fakeJWT
	sessionResult := request(t, ts, admin, "POST", "/api/sessions", map[string]any{
		"name": "warning session", "host": "example.invalid", "port": 22, "user": "test-user", "authType": "password",
		"remark": "clean remark", "options": map[string]any{"loginScript": loginScript},
	}, 201)
	sessionID := sessionResult["session"].(map[string]any)["id"].(string)
	warnings = sessionResult["warnings"].([]any)
	if !hasWarning(warnings, "loginScript", "query_secret") || !hasWarning(warnings, "loginScript", "jwt") {
		t.Fatalf("session warning categories missing: %v", warningKinds(warnings))
	}
	loaded := request(t, ts, admin, "GET", "/api/sessions/"+sessionID, nil, 200)["session"].(map[string]any)
	if loaded["options"].(map[string]any)["loginScript"] != loginScript {
		t.Fatal("session script changed after save")
	}
	if err := s.st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE action='session.create' ORDER BY id DESC LIMIT 1`).Scan(&auditDetail); err != nil {
		t.Fatal("session audit missing")
	}
	if strings.Contains(auditDetail, "fake-script-value") || strings.Contains(auditDetail, "signaturelong") || !strings.Contains(auditDetail, `"field":"loginScript"`) || !strings.Contains(auditDetail, `"kind":"query_secret"`) || !strings.Contains(auditDetail, `"kind":"jwt"`) || !strings.Contains(auditDetail, `"count":1`) {
		t.Fatal("session audit did not contain count-only warnings")
	}
	patchSecret := "gh" + "p_" + "FAKE" + strings.Repeat("B", 32)
	patched := request(t, ts, admin, "PATCH", "/api/sessions/"+sessionID, map[string]any{"remark": patchSecret}, 200)
	if !hasWarning(patched["warnings"].([]any), "remark", "github_token") {
		t.Fatal("session patch warning missing")
	}
	loaded = request(t, ts, admin, "GET", "/api/sessions/"+sessionID, nil, 200)["session"].(map[string]any)
	if loaded["remark"] != patchSecret {
		t.Fatal("patched remark changed after save")
	}

	clean := request(t, ts, admin, "POST", "/api/sessions", map[string]any{
		"name": "clean session", "host": "example.invalid", "port": 22, "user": "test-user", "authType": "password",
		"options": map[string]any{"loginScript": "echo hello"},
	}, 201)
	if got, ok := clean["warnings"].([]any); !ok || len(got) != 0 {
		t.Fatal("clean session should have no warnings")
	}
	if got := session.ConfigWarnings(session.Session{Name: "clean", Options: map[string]any{"loginScript": ""}}); len(got) != 0 {
		t.Fatal("empty session text should have no warnings")
	}
	if _, err := repo.Get(context.Background(), sessionID); err != nil {
		t.Fatal("saved session unavailable")
	}
}

func warningKinds(warnings []any) []string {
	kinds := make([]string, 0, len(warnings))
	for _, item := range warnings {
		if warning, ok := item.(map[string]any); ok {
			kinds = append(kinds, warning["field"].(string)+":"+warning["kind"].(string))
		}
	}
	return kinds
}

func hasWarning(warnings []any, field, kind string) bool {
	for _, item := range warnings {
		warning, ok := item.(map[string]any)
		if ok && warning["field"] == field && warning["kind"] == kind && warning["count"] == float64(1) {
			return true
		}
	}
	return false
}

func TestQuickCommandCleanSaveHasNoWarnings(t *testing.T) {
	_, ts, _, _, admin, _ := apiFixture(t)
	out := request(t, ts, admin, "POST", "/api/quick-commands", map[string]any{"name": "clean", "command": "echo hello"}, 201)
	command := out["command"].(map[string]any)
	if _, exists := command["warnings"]; exists {
		t.Fatal("clean command unexpectedly has warnings")
	}
	if _, err := json.Marshal(out); err != nil {
		t.Fatal("response is not JSON")
	}
}
