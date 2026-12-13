// 检测更新的单元测试：版本比较规则 + 发布源成功/失败路径，全部走临时存储与本地假发布源。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		left, right string
		want        int
	}{
		{"0.1.0-alpha.3", "0.1.0-alpha.3", 0},
		{"v0.1.0-alpha.3", "0.1.0-alpha.3", 0},
		{"0.1.0-alpha.4", "0.1.0-alpha.3", 1},
		{"0.1.0-alpha.3", "0.1.0-alpha.4", -1},
		{"0.1.0", "0.1.0-alpha.3", 1}, // 正式版高于同号预发布版
		{"0.1.0-alpha.3", "0.1.0", -1},
		{"0.2.0", "0.1.9", 1},
		{"0.1.10", "0.1.9", 1}, // 数字段按值比较，不是字符串比较
		{"0.1.0-rc.1", "0.1.0-beta.9", 1},
		{"0.1.0-alpha", "0.1.0-alpha.0", -1},
		{"1.0.0", "1.0", 0},
	}
	for _, c := range cases {
		if got := compareVersions(c.left, c.right); got != c.want {
			t.Fatalf("compareVersions(%q,%q) = %d, want %d", c.left, c.right, got, c.want)
		}
	}
}

// updateCall 发一次 GET /api/update/check，绕过 fixture 里只认 GET /api/auth/me 的简化 helper。
func updateCall(t *testing.T, f accountFixture, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", "/api/update/check", nil)
	req.RemoteAddr = "192.0.2.5:12345"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("/api/update/check: want %d got %d (%s)", status, rec.Code, rec.Body.String())
	}
	return rec
}

func TestUpdateCheckReportsNewerRelease(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); !strings.HasPrefix(got, "TermDeck/") {
			t.Errorf("missing User-Agent: %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"tag_name":"v0.1.0-alpha.2","published_at":"2026-11-01T00:00:00Z","html_url":"https://example.invalid/r2"},
			{"tag_name":"v0.2.0","name":"TermDeck 0.2.0","published_at":"2026-12-10T00:00:00Z","html_url":"https://example.invalid/r3","prerelease":true},
			{"tag_name":"v0.3.0","draft":true,"html_url":"https://example.invalid/draft"}
		]`))
	}))
	defer feed.Close()

	f := newAccountFixture(t)
	f.server.updateFeed = feed.URL
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.5:12345", 200)
	cookie := login.Result().Cookies()[0]

	body := updateCall(t, f, cookie, 200).Body.String()
	for _, want := range []string{
		`"currentVersion":"` + Version + `"`,
		`"latestVersion":"0.2.0"`, // 草稿被忽略，取语义版本最大的非草稿
		`"updateAvailable":true`,
		`"releaseUrl":"https://example.invalid/r3"`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in %s", want, body)
		}
	}
}

func TestUpdateCheckUpToDate(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"tag_name":"v` + Version + `","html_url":"https://example.invalid/same","published_at":"2026-12-12T00:00:00Z"}]`))
	}))
	defer feed.Close()

	f := newAccountFixture(t)
	f.server.updateFeed = feed.URL
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.6:12345", 200)
	cookie := login.Result().Cookies()[0]

	body := updateCall(t, f, cookie, 200).Body.String()
	if !strings.Contains(body, `"updateAvailable":false`) {
		t.Fatalf("expected no update: %s", body)
	}
}

// 发布源异常必须如实报错：不能把「查不到」说成「已是最新」。
func TestUpdateCheckFailuresAreReported(t *testing.T) {
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(500)
	}))
	defer broken.Close()
	garbage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"not":"a list"}`))
	}))
	defer garbage.Close()
	draftOnly := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"tag_name":"v9.9.9","draft":true}]`))
	}))
	defer draftOnly.Close()

	for name, feedURL := range map[string]string{
		"http-500":    broken.URL,
		"bad-json":    garbage.URL,
		"no-releases": draftOnly.URL,
		"unreachable": "http://127.0.0.1:1/none",
	} {
		f := newAccountFixture(t)
		f.server.updateFeed = feedURL
		login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.8:12345", 200)
		cookie := login.Result().Cookies()[0]
		body := updateCall(t, f, cookie, 502).Body.String()
		if !strings.Contains(body, `"code":"update_check_failed"`) {
			t.Fatalf("%s: unexpected error body %s", name, body)
		}
		if strings.Contains(body, "updateAvailable") {
			t.Fatalf("%s: failure must not claim a result: %s", name, body)
		}
	}
}

// 未登录不能查（避免把后端变成对外代理）。
func TestUpdateCheckRequiresLogin(t *testing.T) {
	f := newAccountFixture(t)
	f.server.updateFeed = "http://127.0.0.1:1/none"
	req := httptest.NewRequest("GET", "/api/update/check", nil)
	req.RemoteAddr = "192.0.2.9:12345"
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("anonymous update check: want 401 got %d", rec.Code)
	}
}
