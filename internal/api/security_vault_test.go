// Security API integration tests use isolated vault files and administrator sessions.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/vault"
	"testing"
	"time"
)

type apiProtector struct {
	available bool
	fail      bool
}

func (p *apiProtector) Available() bool { return p.available }
func (p *apiProtector) Protect(b []byte) ([]byte, error) {
	return append([]byte("test-only:"), b...), nil
}
func (p *apiProtector) Unprotect(b []byte) ([]byte, error) {
	if p.fail || !p.available {
		return nil, errors.New("unavailable")
	}
	if !bytes.HasPrefix(b, []byte("test-only:")) {
		return nil, errors.New("bad envelope")
	}
	return append([]byte(nil), b[10:]...), nil
}
func securityCall(t *testing.T, f accountFixture, method, path string, body any, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(body)
	r := httptest.NewRequest(method, path, bytes.NewReader(data))
	r.RemoteAddr = "192.0.2.44:1234"
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s: status=%d want=%d", method, path, w.Code, status)
	}
	return w
}
func securityBody(mode, recovery string) map[string]string {
	return map[string]string{"mode": mode, "currentPassword": "tdfx7Km2Q", "recovery": recovery}
}
func TestVaultSecurityAPIModesRecoveryAndThrottle(t *testing.T) {
	f := newAccountFixture(t)
	p := &apiProtector{available: true}
	v := vault.NewWithProtector(f.keyPath, p)
	f.server.vault = v
	// The auth service must share the exact vault whose policy the endpoint mutates.
	f.server.auth = auth.New(f.st, v)
	cookie := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.44:1234", 200).Result().Cookies()[0]
	securityCall(t, f, "GET", "/api/security/vault", nil, nil, 401)
	result := securityCall(t, f, "GET", "/api/security/vault", nil, cookie, 200)
	if !strings.Contains(result.Body.String(), `"mode":"standard"`) {
		t.Fatal("status")
	}
	bad := securityBody("strict", "off")
	bad["currentPassword"] = "wrong"
	securityCall(t, f, "PUT", "/api/security/vault", bad, cookie, 401)
	warning := securityCall(t, f, "PUT", "/api/security/vault", securityBody("strict", "off"), cookie, 200)
	if !strings.Contains(warning.Body.String(), "strict_without_recovery_irreversible") {
		t.Fatal("warning missing")
	}
	generated := securityCall(t, f, "PUT", "/api/security/vault", securityBody("strict", "generate"), cookie, 200)
	var output struct {
		RecoveryCode string `json:"recoveryCode"`
	}
	_ = json.Unmarshal(generated.Body.Bytes(), &output)
	if len(output.RecoveryCode) != 26 {
		t.Fatal("one-time code missing")
	}
	get := securityCall(t, f, "GET", "/api/security/vault", nil, cookie, 200)
	if strings.Contains(get.Body.String(), output.RecoveryCode) || strings.Contains(get.Body.String(), "recoveryCode") {
		t.Fatal("code retained in GET")
	}
	v.Lock()
	p.fail = true
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.45:1234", 200)
	if len(login.Result().Cookies()) == 0 || v.IsUnlocked() {
		t.Fatal("strict blocked authentication or downgraded")
	}
	locked := securityCall(t, f, "GET", "/api/security/vault", nil, cookie, 200)
	if !strings.Contains(locked.Body.String(), `"locked":true`) || !strings.Contains(locked.Body.String(), "strict_requires_this_machine") {
		t.Fatal("strict reason missing")
	}
	now := time.Now()
	f.server.loginLimits.now = func() time.Time { return now }
	for i := 0; i < 5; i++ {
		securityCall(t, f, "POST", "/api/auth/unlock-recovery", map[string]string{"recoveryCode": "wrong"}, cookie, 401)
	}
	limited := securityCall(t, f, "POST", "/api/auth/unlock-recovery", map[string]string{"recoveryCode": output.RecoveryCode}, cookie, 429)
	if limited.Header().Get("Retry-After") != "60" {
		t.Fatal("throttle header")
	}
	now = now.Add(time.Minute)
	securityCall(t, f, "POST", "/api/auth/unlock-recovery", map[string]string{"recoveryCode": output.RecoveryCode}, cookie, 200)
	p.fail = true
	repackaged := securityCall(t, f, "PUT", "/api/security/vault", securityBody("convenience", "off"), cookie, 200)
	if !strings.Contains(repackaged.Body.String(), `"downgradedFrom":"strict"`) || !strings.Contains(repackaged.Body.String(), `"warning":"strict_recovery_repackage"`) {
		t.Fatal("recovery repackage warning missing")
	}
	p.fail = false
	v.Lock()
	if e := v.UnlockRecovery(output.RecoveryCode); e == nil {
		t.Fatal("revoked code accepted")
	}
	if e := v.Unlock("tdfx7Km2Q"); e != nil {
		t.Fatal(e)
	}
	securityCall(t, f, "PUT", "/api/security/vault", securityBody("standard", "generate"), cookie, 200)
	changed := f.call(t, "/api/auth/password", passwordBody("tdfx7Km2Q", strings.Repeat("n", 16)), cookie, "192.0.2.44:1234", 200)
	if !strings.Contains(changed.Body.String(), `"recoveryInvalidated":true`) {
		t.Fatal("missing invalidation notice")
	}
	var repackageDetail string
	if err := f.st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE action='vault.recovery.repackage'`).Scan(&repackageDetail); err != nil || !strings.Contains(repackageDetail, `"via":"recovery"`) {
		t.Fatal("recovery audit missing", err)
	}
	var count int
	f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action IN ('vault.mode.change','vault.recovery.generate','vault.recovery.remove','vault.unlock.recovery')`).Scan(&count)
	if count != 7 {
		t.Fatalf("audits %d", count)
	}
	rows, e := f.st.DB().Query(`SELECT detail_json FROM audit_log`)
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	for rows.Next() {
		var detail string
		_ = rows.Scan(&detail)
		if strings.Contains(detail, output.RecoveryCode) || strings.Contains(detail, "tdfx7Km2Q") {
			t.Fatal("audit leaked secret")
		}
	}
}
func TestConvenienceStartupUnlockAudit(t *testing.T) {
	f := newAccountFixture(t)
	p := &apiProtector{available: true}
	v := vault.NewWithProtector(f.keyPath, p)
	if err := v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	if _, err := v.ChangeMode("tdfx7Km2Q", vault.Convenience, "off", nil); err != nil {
		t.Fatal(err)
	}
	v.Lock()
	if err := f.server.SetVault(v); err != nil {
		t.Fatal(err)
	}
	if !v.IsUnlocked() {
		t.Fatal("startup OS unlock missing")
	}
	var count int
	if err := f.st.DB().QueryRow(`SELECT count(*) FROM audit_log WHERE action='vault.unlock.os'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("OS audit missing", err)
	}
}

func TestVaultSecurityUnsupportedAndAtomicAudit(t *testing.T) {
	f := newAccountFixture(t)
	p := &apiProtector{available: false}
	v := vault.NewWithProtector(f.keyPath, p)
	f.server.vault = v
	f.server.auth = auth.New(f.st, v)
	cookie := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.44:1234", 200).Result().Cookies()[0]
	response := securityCall(t, f, "PUT", "/api/security/vault", securityBody("convenience", "off"), cookie, 422)
	if !strings.Contains(response.Body.String(), "dpapi_unsupported") {
		t.Fatal("wrong platform error")
	}
	original, _ := os.ReadFile(f.keyPath)
	_, e := f.st.DB().Exec(`CREATE TRIGGER reject_vault_audit BEFORE INSERT ON audit_log WHEN NEW.action='vault.recovery.generate' BEGIN SELECT RAISE(ABORT,'injected'); END`)
	if e != nil {
		t.Fatal(e)
	}
	securityCall(t, f, "PUT", "/api/security/vault", securityBody("standard", "generate"), cookie, 500)
	after, _ := os.ReadFile(f.keyPath)
	if !bytes.Equal(original, after) {
		t.Fatal("failed audit did not roll back file")
	}
}
