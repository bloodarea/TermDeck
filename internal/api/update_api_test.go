// 检测更新的单元测试：版本比较规则 + 发布源成功/失败路径，全部走临时存储与本地假发布源。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
	return updateCallAt(t, f, cookie, "/api/update/check", status)
}

// updateCallAt 与 updateCall 相同，但可以带上查询串（例如 ?force=1）。
func updateCallAt(t *testing.T, f accountFixture, cookie *http.Cookie, path string, status int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = "192.0.2.5:12345"
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("%s: want %d got %d (%s)", path, status, rec.Code, rec.Body.String())
	}
	return rec
}

// loginCookie 登录一次并返回会话 Cookie：新用例都要先过鉴权才能打更新接口。
func loginCookie(t *testing.T, f accountFixture, ip string) *http.Cookie {
	t.Helper()
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, ip, 200)
	return login.Result().Cookies()[0]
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

// —— 检查结果缓存 ——

// countingFeed 是一个会数访问次数的假发布源：用来证明缓存真的挡住了上游请求。
type countingFeed struct {
	srv   *httptest.Server
	hits  atomic.Int32
	fail  atomic.Bool
	empty atomic.Bool
	// delay 让上游变慢，用来把并发请求压进同一个抓取窗口。
	delay time.Duration
	tag   string
}

func newCountingFeed(t *testing.T, tag string) *countingFeed {
	t.Helper()
	feed := &countingFeed{tag: tag}
	feed.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		feed.hits.Add(1)
		if feed.delay > 0 {
			time.Sleep(feed.delay)
		}
		if feed.fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if feed.empty.Load() {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`[{"tag_name":"v0.9.0","name":"TermDeck 0.9.0","html_url":"https://example.invalid/` + feed.tag + `","published_at":"2026-12-12T00:00:00Z"}]`))
	}))
	t.Cleanup(feed.srv.Close)
	return feed
}

// 60 秒内的重复点击必须复用上次结果，并且如实标出 cached。
func TestUpdateCheckCachesRepeatedChecks(t *testing.T) {
	feed := newCountingFeed(t, "cache")
	f := newAccountFixture(t)
	f.server.updateFeed = feed.srv.URL
	cookie := loginCookie(t, f, "192.0.2.30:12345")

	first := decodeBody(t, updateCall(t, f, cookie, 200))
	if first["cached"] != false {
		t.Fatalf("first check must fetch upstream, cached = %v", first["cached"])
	}
	if first["latestVersion"] != "0.9.0" {
		t.Fatalf("latestVersion = %v", first["latestVersion"])
	}
	if got := feed.hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}

	second := decodeBody(t, updateCall(t, f, cookie, 200))
	if second["cached"] != true {
		t.Fatalf("second check must be served from cache, cached = %v", second["cached"])
	}
	if second["checkedAt"] != first["checkedAt"] {
		t.Fatalf("cache hit must report the original checkedAt: %v vs %v", second["checkedAt"], first["checkedAt"])
	}
	if second["latestVersion"] != "0.9.0" {
		t.Fatalf("cached result changed: %v", second["latestVersion"])
	}
	if got := feed.hits.Load(); got != 1 {
		t.Fatalf("cache hit must not touch upstream, hits = %d", got)
	}

	// force=1 / force=true（大小写不敏感）都必须绕过缓存重新抓。
	for _, query := range []string{"?force=1", "?force=true", "?force=TRUE"} {
		body := decodeBody(t, updateCallAt(t, f, cookie, "/api/update/check"+query, 200))
		if body["cached"] != false {
			t.Fatalf("%s: cached = %v", query, body["cached"])
		}
	}
	if got := feed.hits.Load(); got != 4 {
		t.Fatalf("force checks must refetch: hits = %d, want 4", got)
	}
}

// 失败结果不能进缓存：偶发的 502 / 空列表不能被粘住 60 秒。
func TestUpdateCheckFailuresAreNotCached(t *testing.T) {
	feed := newCountingFeed(t, "fail")
	feed.fail.Store(true)
	f := newAccountFixture(t)
	f.server.updateFeed = feed.srv.URL
	cookie := loginCookie(t, f, "192.0.2.32:12345")

	for i := 0; i < 2; i++ {
		body := updateCall(t, f, cookie, 502).Body.String()
		if !strings.Contains(body, `"code":"update_check_failed"`) {
			t.Fatalf("attempt %d: unexpected body %s", i, body)
		}
	}
	if got := feed.hits.Load(); got != 2 {
		t.Fatalf("failed check must be retried upstream: hits = %d, want 2", got)
	}

	// 「发布源里没有可用版本」同样属于失败，不能缓存。
	feed.fail.Store(false)
	feed.empty.Store(true)
	if body := updateCall(t, f, cookie, 502).Body.String(); !strings.Contains(body, `"code":"update_check_failed"`) {
		t.Fatalf("empty feed: unexpected body %s", body)
	}
	if got := feed.hits.Load(); got != 3 {
		t.Fatalf("empty feed must be retried upstream: hits = %d, want 3", got)
	}

	// 恢复后第一次必须是真抓：失败没有留下缓存。
	feed.empty.Store(false)
	body := decodeBody(t, updateCall(t, f, cookie, 200))
	if body["cached"] != false {
		t.Fatalf("recovered check must fetch again, cached = %v", body["cached"])
	}
	if got := feed.hits.Load(); got != 4 {
		t.Fatalf("upstream hits = %d, want 4", got)
	}
}

// TTL 过期后必须重新抓：测试直接改 cache.ttl，不靠 sleep 之外的时间魔法。
func TestUpdateCheckCacheExpires(t *testing.T) {
	feed := newCountingFeed(t, "ttl")
	f := newAccountFixture(t)
	f.server.updateFeed = feed.srv.URL
	f.server.updateCheckCache.ttl = 2 * time.Millisecond
	cookie := loginCookie(t, f, "192.0.2.33:12345")

	if body := decodeBody(t, updateCall(t, f, cookie, 200)); body["cached"] != false {
		t.Fatalf("first check must fetch upstream, cached = %v", body["cached"])
	}
	time.Sleep(20 * time.Millisecond)
	body := decodeBody(t, updateCall(t, f, cookie, 200))
	if body["cached"] != false {
		t.Fatalf("expired cache must refetch, cached = %v", body["cached"])
	}
	if got := feed.hits.Load(); got != 2 {
		t.Fatalf("upstream hits = %d, want 2", got)
	}
}

// 缓存按发布源分区：换发布源后绝不能把上一个源的结果当成新的。
func TestUpdateCheckCacheIsPerFeed(t *testing.T) {
	first := newCountingFeed(t, "feed-a")
	second := newCountingFeed(t, "feed-b")
	f := newAccountFixture(t)
	cookie := loginCookie(t, f, "192.0.2.34:12345")

	f.server.updateFeed = first.srv.URL
	bodyA := decodeBody(t, updateCall(t, f, cookie, 200))
	if bodyA["cached"] != false || bodyA["releaseUrl"] != "https://example.invalid/feed-a" {
		t.Fatalf("feed A: %v", bodyA)
	}

	f.server.updateFeed = second.srv.URL
	bodyB := decodeBody(t, updateCall(t, f, cookie, 200))
	if bodyB["cached"] != false || bodyB["releaseUrl"] != "https://example.invalid/feed-b" {
		t.Fatalf("switching feed must not reuse the old hit: %v", bodyB)
	}
	again := decodeBody(t, updateCall(t, f, cookie, 200))
	if again["cached"] != true || again["releaseUrl"] != "https://example.invalid/feed-b" {
		t.Fatalf("feed B must be cached: %v", again)
	}
	if got := first.hits.Load(); got != 1 {
		t.Fatalf("feed A hits = %d, want 1", got)
	}
	if got := second.hits.Load(); got != 1 {
		t.Fatalf("feed B hits = %d, want 1", got)
	}
}

// 并发点击不能同时打两次上游：缓存互斥同时充当单飞。
func TestUpdateCheckConcurrentRequestsFetchOnce(t *testing.T) {
	feed := newCountingFeed(t, "concurrent")
	feed.delay = 40 * time.Millisecond
	f := newAccountFixture(t)
	f.server.updateFeed = feed.srv.URL
	cookie := loginCookie(t, f, "192.0.2.35:12345")

	const n = 8
	codes := make([]int, n)
	bodies := make([]string, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req := httptest.NewRequest("GET", "/api/update/check", nil)
			req.RemoteAddr = "192.0.2.35:12345"
			req.AddCookie(cookie)
			rec := httptest.NewRecorder()
			f.handler.ServeHTTP(rec, req)
			codes[i], bodies[i] = rec.Code, rec.Body.String()
		}(i)
	}
	close(start)
	wg.Wait()

	if got := feed.hits.Load(); got != 1 {
		t.Fatalf("concurrent checks must share one upstream request, hits = %d", got)
	}
	fresh := 0
	for i := 0; i < n; i++ {
		if codes[i] != 200 {
			t.Fatalf("request %d: code %d (%s)", i, codes[i], bodies[i])
		}
		if strings.Contains(bodies[i], `"cached":false`) {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatalf("exactly one request fetched upstream, got %d", fresh)
	}
}
