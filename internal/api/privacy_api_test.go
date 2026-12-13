// Tests for administrator-only privacy-rule HTTP lifecycle.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Global scanner snapshots require serial tests and explicit cleanup.
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"termdeck/internal/auth"
	"termdeck/internal/config"
	"termdeck/internal/privacy"
	"termdeck/internal/store"
)

func newPrivacyAPITestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	t.Cleanup(func() { _ = privacy.SetCustomRules(nil) })
	st, err := store.Open(filepath.Join(t.TempDir(), "privacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return New(config.Default(), nil, nil, st, slog.New(slog.NewTextHandler(io.Discard, nil))), st
}

func privacyRequest(s *Server, principal auth.Principal, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
	rec := httptest.NewRecorder()
	s.handlePrivacyRules(rec, req)
	return rec
}

func TestPrivacyRulesAdminCRUDAndAgentForbidden(t *testing.T) {
	s, _ := newPrivacyAPITestServer(t)
	admin := auth.Principal{ID: "admin-id", Role: "admin"}
	agent := auth.Principal{ID: "agent-id", Role: "agent"}
	if got := privacyRequest(s, admin, "GET", "/api/privacy/rules", "").Code; got != 200 {
		t.Fatalf("admin list status = %d", got)
	}
	created := privacyRequest(s, admin, "POST", "/api/privacy/rules", `{"name":"internal marker","kind":"CUSTOM","type":"word","pattern":"acme-internal","action":"mask"}`)
	if created.Code != 201 {
		t.Fatalf("create status = %d, body=%s", created.Code, created.Body.String())
	}
	var envelope struct {
		Rule store.RedactionRule `json:"rule"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &envelope); err != nil || envelope.Rule.ID == "" {
		t.Fatalf("invalid create response: rule=%+v err=%v", envelope.Rule, err)
	}
	if !envelope.Rule.Enabled {
		t.Fatal("omitted enabled must default to true")
	}
	id := envelope.Rule.ID
	updated := privacyRequest(s, admin, "PUT", "/api/privacy/rules/"+id, `{"name":"renamed marker","kind":"CUSTOM","type":"word","pattern":"acme-internal","action":"mask","enabled":true}`)
	if updated.Code != 200 {
		t.Fatalf("update status = %d, body=%s", updated.Code, updated.Body.String())
	}
	deleted := privacyRequest(s, admin, "DELETE", "/api/privacy/rules/"+id, "")
	if deleted.Code != 204 {
		t.Fatalf("delete status = %d, body=%s", deleted.Code, deleted.Body.String())
	}
	for _, tc := range []struct{ method, path, body string }{
		{"GET", "/api/privacy/rules", ""},
		{"POST", "/api/privacy/rules", `{}`},
		{"PUT", "/api/privacy/rules/absent", `{}`},
		{"DELETE", "/api/privacy/rules/absent", ""},
	} {
		if got := privacyRequest(s, agent, tc.method, tc.path, tc.body).Code; got != 403 {
			t.Errorf("agent %s %s status = %d, want 403", tc.method, tc.path, got)
		}
	}
	if got := privacyRequest(s, admin, "PATCH", "/api/privacy/rules", "").Code; got != 405 {
		t.Fatalf("unsupported method status = %d, want 405", got)
	}
	for _, method := range []string{"PUT", "DELETE"} {
		if got := privacyRequest(s, admin, method, "/api/privacy/rules/missing", `{}`).Code; got != 404 {
			t.Errorf("missing rule %s status = %d, want 404", method, got)
		}
	}
}

func TestPrivacyRulesInvalidInputsReturn422(t *testing.T) {
	s, _ := newPrivacyAPITestServer(t)
	cases := []struct{ name, body string }{
		{"unknown field", `{"name":"x","kind":"CUSTOM","type":"word","pattern":"marker","action":"mask","other":true}`},
		{"empty name", `{"name":"","kind":"CUSTOM","type":"word","pattern":"marker","action":"mask"}`},
		{"invalid kind", `{"name":"x","kind":"not-a-kind","type":"word","pattern":"marker","action":"mask"}`},
		{"invalid type", `{"name":"x","kind":"CUSTOM","type":"nope","pattern":"marker","action":"mask"}`},
		{"invalid action", `{"name":"x","kind":"CUSTOM","type":"word","pattern":"marker","action":"nope"}`},
		{"empty pattern", `{"name":"x","kind":"CUSTOM","type":"word","pattern":"","action":"mask"}`},
		{"regex too long", `{"name":"x","kind":"CUSTOM","type":"regex","pattern":"` + strings.Repeat("a", 301) + `","action":"mask"}`},
		{"invalid regex", `{"name":"x","kind":"CUSTOM","type":"regex","pattern":"(","action":"mask"}`},
		{"regex matches empty", `{"name":"x","kind":"CUSTOM","type":"regex","pattern":"a*","action":"mask"}`},
		{"short word", `{"name":"x","kind":"CUSTOM","type":"word","pattern":"a","action":"mask"}`},
		{"short prefix", `{"name":"x","kind":"CUSTOM","type":"prefix","pattern":"ab","action":"mask"}`},
		{"long prefix", `{"name":"x","kind":"CUSTOM","type":"prefix","pattern":"` + strings.Repeat("a", 65) + `","action":"mask"}`},
	}
	admin := auth.Principal{ID: "admin-id", Role: "admin"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := privacyRequest(s, admin, "POST", "/api/privacy/rules", tc.body)
			if rec.Code != 422 {
				t.Fatalf("status = %d, want 422: %s", rec.Code, rec.Body.String())
			}
		})
	}
	for i := 0; i < 32; i++ {
		body := fmt.Sprintf(`{"name":"rule-%d","kind":"CUSTOM","type":"word","pattern":"word-%d","action":"mask"}`, i, i)
		if rec := privacyRequest(s, admin, "POST", "/api/privacy/rules", body); rec.Code != 201 {
			t.Fatalf("create rule %d status = %d: %s", i, rec.Code, rec.Body.String())
		}
	}
	if rec := privacyRequest(s, admin, "POST", "/api/privacy/rules", `{"name":"overflow","kind":"CUSTOM","type":"word","pattern":"overflow","action":"mask"}`); rec.Code != 422 {
		t.Fatalf("33rd rule status = %d, want 422", rec.Code)
	}
}

func TestPrivacyRulesMaskCommandLifecycleAndAuditRedaction(t *testing.T) {
	s, st := newPrivacyAPITestServer(t)
	admin := auth.Principal{ID: "admin-id", Role: "admin"}
	input := `{"name":"internal marker","kind":"CUSTOM","type":"word","pattern":"acme-internal","action":"mask"}`
	created := privacyRequest(s, admin, "POST", "/api/privacy/rules", input)
	if created.Code != 201 {
		t.Fatalf("create status = %d: %s", created.Code, created.Body.String())
	}
	if got := MaskCommand("echo acme-internal-xyz"); !strings.Contains(got, "***") || strings.Contains(got, "acme-internal") {
		t.Fatalf("custom rule did not mask command: %q", got)
	}
	var envelope struct {
		Rule store.RedactionRule `json:"rule"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if rec := privacyRequest(s, admin, "DELETE", "/api/privacy/rules/"+envelope.Rule.ID, ""); rec.Code != 204 {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := MaskCommand("echo acme-internal-xyz"); !strings.Contains(got, "acme-internal") {
		t.Fatalf("deleted rule still masks command: %q", got)
	}
	var detail string
	if err := st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE action='privacy.rule.create' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(detail, "internal marker") || !strings.Contains(detail, "CUSTOM") || !strings.Contains(detail, "word") || strings.Contains(detail, "acme-internal") {
		t.Fatalf("unexpected privacy-rule audit metadata: %s", detail)
	}
}

func TestPrivacyRulesReloadLoadsPersistedRules(t *testing.T) {
	_, st := newPrivacyAPITestServer(t)
	_, err := st.SaveRedactionRule(context.Background(), "", store.RedactionRuleInput{Name: "persisted", Kind: "CUSTOM", Type: "word", Pattern: "saved-marker", Action: "mask", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	_ = New(config.Default(), nil, nil, st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if got := MaskCommand("saved-marker"); !strings.Contains(got, "***") {
		t.Fatalf("persisted rule was not loaded: %q", got)
	}
}

func TestPrivacyRulesHandlerAuthRouteSmoke(t *testing.T) {
	s, _ := newPrivacyAPITestServer(t)
	h := http.HandlerFunc(s.protected)
	req := httptest.NewRequest("GET", "/api/privacy/rules", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 { // a missing principal must not bypass admin authorization
		t.Fatalf("missing principal status = %d", rec.Code)
	}
	req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{ID: "admin-id", Role: "admin"}))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("protected route status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestPrivacyRulesExplicitDisabledAndReloadFailure(t *testing.T) {
	s, st := newPrivacyAPITestServer(t)
	admin := auth.Principal{ID: "admin-id", Role: "admin"}
	rec := privacyRequest(s, admin, "POST", "/api/privacy/rules", `{"name":"disabled marker","kind":"CUSTOM","type":"word","pattern":"disabled-marker","action":"mask","enabled":false}`)
	if rec.Code != 201 {
		t.Fatalf("disabled rule status = %d: %s", rec.Code, rec.Body.String())
	}
	if got := MaskCommand("disabled-marker"); got != "disabled-marker" {
		t.Fatalf("disabled rule must not mask: %q", got)
	}
	// Force a storage-side inconsistency after validation to exercise the
	// post-commit publication failure without coupling to scanner internals.
	if _, err := st.DB().Exec(`CREATE TRIGGER corrupt_privacy_rule AFTER INSERT ON redaction_rules BEGIN UPDATE redaction_rules SET pattern='' WHERE id=NEW.id; END`); err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	rec = privacyRequest(s, admin, "POST", "/api/privacy/rules", `{"name":"reload failure","kind":"CUSTOM","type":"word","pattern":"private-pattern-marker","action":"mask"}`)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "已保存") {
		t.Fatalf("reload failure status = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "private-pattern-marker") || strings.Contains(logs.String(), "private-pattern-marker") || !strings.Contains(logs.String(), "WARN") {
		t.Fatal("reload failure must warn without exposing the pattern")
	}
	rules, err := st.ListRedactionRules(context.Background())
	if err != nil || len(rules) != 2 {
		t.Fatalf("write must remain committed: count=%d err=%v", len(rules), err)
	}
	if got := MaskCommand("private-pattern-marker"); got != "private-pattern-marker" {
		t.Fatalf("failed publication changed the prior snapshot: %q", got)
	}
}
