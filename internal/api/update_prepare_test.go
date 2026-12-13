// update_prepare_test.go：自动更新「准备/应用」的契约测试——全部走临时目录与本地假发布源，不碰真实数据目录。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 危险条目名（`../`、盘符、反斜杠开头）由 archive/zip 写入器自己会拒绝，所以先写等长的安全名，
//     再按字节替换成危险名焊进 zip——这样样本才真的能走到引擎的解压校验上。
//  2. 每个用例都要独立 fixture：prepare 有互斥锁与 pending.json，共用实例会让 409 用例互相污染。
package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"net/http"
	"net/http/httptest"

	"termdeck/internal/store"
)

// —— 假发布源 ——

type feedRelease struct {
	TagName     string      `json:"tag_name"`
	Name        string      `json:"name"`
	PublishedAt string      `json:"published_at"`
	Prerelease  bool        `json:"prerelease"`
	Draft       bool        `json:"draft"`
	Assets      []feedAsset `json:"assets"`
}

type feedAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int    `json:"size"`
}

// serveRelease 让当前 fixture 指向一个只发布 tag 的本地假发布源，资产从 assets 里按名字取。
func (f *updateFixture) serveRelease(t *testing.T, tag string, assets map[string][]byte) {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/asset/")
		if body, ok := assets[name]; ok {
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(body)
			return
		}
		if r.URL.Path != "/releases" {
			http.NotFound(w, r)
			return
		}
		// 只数「发布列表」请求：资产下载走同一个 server，但不算一次上游查询。
		f.feedHits.Add(1)
		names := make([]string, 0, len(assets))
		for asset := range assets {
			names = append(names, asset)
		}
		sort.Strings(names)
		list := make([]feedAsset, 0, len(names))
		for _, asset := range names {
			list = append(list, feedAsset{Name: asset, BrowserDownloadURL: srv.URL + "/asset/" + asset, Size: len(assets[asset])})
		}
		release := feedRelease{
			TagName:     tag,
			Name:        "TermDeck " + tag,
			PublishedAt: "2026-12-12T00:00:00Z",
			Assets:      list,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]feedRelease{release})
	}))
	t.Cleanup(srv.Close)
	f.server.updateFeed = srv.URL + "/releases"
}

// —— 包与清单构造 ——

func updateManifestJSON(t *testing.T, version string, dataVersion int, minLauncher string) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"product":            "TermDeck",
		"version":            version,
		"channel":            "alpha",
		"platform":           "windows-x64",
		"dataVersion":        dataVersion,
		"minLauncherVersion": minLauncher,
		"launcher":           "TermDeck.exe",
		"core":               "core/termdeck-core.exe",
		"ui":                 "app",
		"data":               "data",
		"generatedAt":        "2026-12-12T00:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// standardPackageFiles 是一个合法发布包的全部文件（结构与 scripts/package-alpha.ps1 一致）。
func standardPackageFiles(t *testing.T, version string, dataVersion int, minLauncher string) map[string][]byte {
	t.Helper()
	return map[string][]byte{
		"version.json":            updateManifestJSON(t, version, dataVersion, minLauncher),
		"TermDeck.exe":            []byte("launcher-binary"),
		"core/termdeck-core.exe":  []byte("core-binary"),
		"app/index.html":          []byte("<html>TermDeck</html>"),
		"app/assets/index-abc.js": []byte("console.log('hi')"),
	}
}

func zipFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create %q: %v", name, err)
		}
		if _, err = w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// patchZipEntryName 把 zip 里等长的条目名换成危险名（本地头与中央目录两处一起换），
// 用来构造 archive/zip 写入器自己会拒绝的 zip-slip 样本。
func patchZipEntryName(t *testing.T, raw []byte, from, to string) []byte {
	t.Helper()
	if len(from) != len(to) {
		t.Fatalf("entry name length mismatch: %q vs %q", from, to)
	}
	out := bytes.ReplaceAll(raw, []byte(from), []byte(to))
	if bytes.Equal(out, raw) {
		t.Fatalf("entry %q not found in archive", from)
	}
	return out
}

// symlinkZip 生成一个含符号链接条目的包：解压器必须拒绝，而不是把链接解出来。
func symlinkZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	header := &zip.FileHeader{Name: "link.txt", Method: zip.Deflate}
	header.SetMode(os.ModeSymlink | 0o777)
	w, err := zw.CreateHeader(header)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("../../outside.txt")); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func sha256Hex(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// releaseAssets 把包与校验文件配成一对发布资产；sumsOverride 用来构造「哈希不符」。
func releaseAssets(t *testing.T, version string, pkg []byte, sumsOverride string) (string, map[string][]byte) {
	t.Helper()
	zipName := "TermDeck-" + version + "-Windows-x64.zip"
	digest := sha256Hex(pkg)
	if sumsOverride != "" {
		digest = sumsOverride
	}
	sums := digest + "  " + zipName + "\n"
	return zipName, map[string][]byte{zipName: pkg, "SHA256SUMS": []byte(sums)}
}

// —— fixture ——

type updateFixture struct {
	accountFixture
	cookie *http.Cookie
	// feedHits 数「发布列表」被请求的次数：用来证明「检测更新」的缓存能在准备阶段复用。
	feedHits atomic.Int32
}

func newUpdateFixture(t *testing.T) *updateFixture {
	t.Helper()
	f := &updateFixture{accountFixture: newAccountFixture(t)}
	// 默认把更新根目录与数据库都指到临时位置：真实 data\updates 绝不能被测试写脏。
	f.server.updateRoot = filepath.Join(t.TempDir(), "updates")
	f.server.cfg.DBPath = ":memory:"
	f.server.launcherVersion = "0.1.0"
	login := f.call(t, "/api/auth/login", loginBody("tdfx7Km2Q"), nil, "192.0.2.20:12345", 200)
	f.cookie = login.Result().Cookies()[0]
	return f
}

func (f *updateFixture) do(t *testing.T, method, path string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = "192.0.2.20:12345"
	req.AddCookie(f.cookie)
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != want {
		t.Fatalf("%s %s: want %d got %d (%s)", method, path, want, rec.Code, rec.Body.String())
	}
	return rec
}

func (f *updateFixture) prepare(t *testing.T, want int) *httptest.ResponseRecorder {
	t.Helper()
	return f.do(t, "POST", "/api/update/prepare", want)
}

func (f *updateFixture) readPending(t *testing.T) pendingUpdate {
	t.Helper()
	raw, err := os.ReadFile(f.server.pendingPath())
	if err != nil {
		t.Fatalf("read pending.json: %v", err)
	}
	var pending pendingUpdate
	if err = json.Unmarshal(raw, &pending); err != nil {
		t.Fatalf("parse pending.json: %v", err)
	}
	return pending
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return out
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	body := decodeBody(t, rec)
	inner, ok := body["error"].(map[string]any)
	if !ok {
		t.Fatalf("missing error envelope: %s", rec.Body.String())
	}
	code, _ := inner["code"].(string)
	return code
}

// —— 用例 ——

func TestUpdatePrepareWritesReadyPackage(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	body := decodeBody(t, f.prepare(t, 200))
	if body["version"] != "0.9.0" {
		t.Fatalf("version = %v", body["version"])
	}
	if body["packageSha256"] != sha256Hex(pkg) {
		t.Fatalf("packageSha256 = %v", body["packageSha256"])
	}
	if body["launcherVerified"] != true {
		t.Fatalf("launcherVerified = %v", body["launcherVerified"])
	}
	if downloaded, _ := body["downloadBytes"].(float64); int(downloaded) != len(pkg) {
		t.Fatalf("downloadBytes = %v, want %d", body["downloadBytes"], len(pkg))
	}

	pkgDir := filepath.Join(f.server.updateRoot, "0.9.0")
	for _, want := range []string{
		filepath.Join(pkgDir, "package.zip"),
		filepath.Join(pkgDir, "SHA256SUMS"),
		filepath.Join(pkgDir, "staging", "version.json"),
		filepath.Join(pkgDir, "staging", "TermDeck.exe"),
		filepath.Join(pkgDir, "staging", "core", "termdeck-core.exe"),
		filepath.Join(pkgDir, "staging", "app", "index.html"),
		filepath.Join(pkgDir, "staging", "app", "assets", "index-abc.js"),
	} {
		if _, err := os.Stat(want); err != nil {
			t.Fatalf("missing staged file %s: %v", want, err)
		}
	}

	pending := f.readPending(t)
	if pending.Apply || pending.Version != "0.9.0" || pending.PackageSha256 != sha256Hex(pkg) {
		t.Fatalf("pending = %+v", pending)
	}
	if !filepath.IsAbs(pending.Staging) || pending.Staging != filepath.Join(pkgDir, "staging") {
		t.Fatalf("pending staging = %q", pending.Staging)
	}
	if pending.Components.Launcher != "TermDeck.exe" || pending.Components.Core != "core/termdeck-core.exe" || pending.Components.UI != "app" {
		t.Fatalf("components = %+v", pending.Components)
	}
	if _, err := os.Stat(f.server.pendingPath() + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("tmp state file left behind")
	}

	status := decodeBody(t, f.do(t, "GET", "/api/update/status", 200))
	if status["state"] != "ready" || status["version"] != "0.9.0" || status["preparedAt"] == "" {
		t.Fatalf("status = %v", status)
	}
}

// 独立安装直接跑引擎时没有外壳契约版本：不阻断，但要如实报告「未校验」。
func TestUpdatePrepareSkipsLauncherCheckWithoutShell(t *testing.T) {
	f := newUpdateFixture(t)
	f.server.launcherVersion = ""
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "9.9.9"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	body := decodeBody(t, f.prepare(t, 200))
	if body["launcherVerified"] != false {
		t.Fatalf("launcherVerified = %v", body["launcherVerified"])
	}
}

func TestUpdatePrepareRejectsChecksumMismatch(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, strings.Repeat("0", 64))
	f.serveRelease(t, "v0.9.0", assets)

	rec := f.prepare(t, 502)
	if code := errorCode(t, rec); code != "update_checksum_mismatch" {
		t.Fatalf("code = %s", code)
	}
	if _, err := os.Stat(filepath.Join(f.server.updateRoot, "0.9.0", "package.zip")); !os.IsNotExist(err) {
		t.Fatal("mismatched package must be deleted")
	}
	if _, err := os.Stat(f.server.pendingPath()); !os.IsNotExist(err) {
		t.Fatal("mismatched package must not be prepared")
	}
}

func TestUpdatePrepareRejectsUnsafeEntries(t *testing.T) {
	cases := []struct {
		name    string
		entry   string
		patched string
	}{
		// 等长替换：先用安全名写入，再换成危险名，绕过 archive/zip 写入器自身的名字校验。
		{"parent-traversal", "zzzzzzz.txt", "../evil.txt"},
		{"drive-letter", "zzzzzzz.txt", "C:/evil.txt"},
		{"leading-backslash", "zzzzz.txt", `\evil.txt`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newUpdateFixture(t)
			files := standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0")
			files[c.entry] = []byte("pwned")
			raw := patchZipEntryName(t, zipFiles(t, files), c.entry, c.patched)
			_, assets := releaseAssets(t, "0.9.0", raw, "")
			f.serveRelease(t, "v0.9.0", assets)

			rec := f.prepare(t, 502)
			if code := errorCode(t, rec); code != "update_package_unsafe" {
				t.Fatalf("code = %s", code)
			}
			pkgDir := filepath.Join(f.server.updateRoot, "0.9.0")
			if _, err := os.Stat(filepath.Join(pkgDir, "staging")); !os.IsNotExist(err) {
				t.Fatal("staging must be cleaned after unsafe package")
			}
			if _, err := os.Stat(filepath.Join(pkgDir, "evil.txt")); !os.IsNotExist(err) {
				t.Fatal("zip-slip entry escaped staging")
			}
			if _, err := os.Stat(f.server.pendingPath()); !os.IsNotExist(err) {
				t.Fatal("unsafe package must not be prepared")
			}
		})
	}

	t.Run("symlink", func(t *testing.T) {
		f := newUpdateFixture(t)
		raw := symlinkZip(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
		_, assets := releaseAssets(t, "0.9.0", raw, "")
		f.serveRelease(t, "v0.9.0", assets)
		if code := errorCode(t, f.prepare(t, 502)); code != "update_package_unsafe" {
			t.Fatalf("code = %s", code)
		}
	})
}

func TestUpdatePrepareRejectsNewerDataVersion(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion+1, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	rec := f.prepare(t, 422)
	if code := errorCode(t, rec); code != "update_incompatible" {
		t.Fatalf("code = %s", code)
	}
	if _, err := os.Stat(f.server.pendingPath()); !os.IsNotExist(err) {
		t.Fatal("incompatible package must not be prepared")
	}
}

func TestUpdatePrepareRejectsOldLauncher(t *testing.T) {
	f := newUpdateFixture(t)
	f.server.launcherVersion = "0.0.9"
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	rec := f.prepare(t, 422)
	if code := errorCode(t, rec); code != "update_incompatible" {
		t.Fatalf("code = %s", code)
	}
	if _, err := os.Stat(f.server.pendingPath()); !os.IsNotExist(err) {
		t.Fatal("package for newer launcher must not be prepared")
	}
}

func TestUpdatePrepareRejectsMismatchedManifest(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(map[string]any)
		wantErr string
	}{
		{"product", func(m map[string]any) { m["product"] = "OtherDeck" }, "update_manifest_invalid"},
		{"platform", func(m map[string]any) { m["platform"] = "darwin-arm64" }, "update_manifest_invalid"},
		{"version", func(m map[string]any) { m["version"] = "0.8.0" }, "update_manifest_invalid"},
		{"missing-core-file", func(m map[string]any) { m["core"] = "core/not-there.exe" }, "update_manifest_invalid"},
		{"traversal-component", func(m map[string]any) { m["ui"] = "../app" }, "update_manifest_invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newUpdateFixture(t)
			files := standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0")
			var manifest map[string]any
			if err := json.Unmarshal(files["version.json"], &manifest); err != nil {
				t.Fatal(err)
			}
			c.mutate(manifest)
			raw, err := json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
			files["version.json"] = raw
			pkg := zipFiles(t, files)
			_, assets := releaseAssets(t, "0.9.0", pkg, "")
			f.serveRelease(t, "v0.9.0", assets)

			rec := f.prepare(t, 502)
			if code := errorCode(t, rec); code != c.wantErr {
				t.Fatalf("code = %s", code)
			}
			if _, err := os.Stat(f.server.pendingPath()); !os.IsNotExist(err) {
				t.Fatal("invalid manifest must not be prepared")
			}
		})
	}
}

func TestUpdatePrepareRejectsDuplicate(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	f.prepare(t, 200)
	rec := f.prepare(t, 409)
	if code := errorCode(t, rec); code != "update_busy" {
		t.Fatalf("code = %s", code)
	}
}

func TestUpdatePrepareRejectsNoUpdate(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, Version, store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, Version, pkg, "")
	f.serveRelease(t, "v"+Version, assets)

	rec := f.prepare(t, 422)
	if code := errorCode(t, rec); code != "update_not_available" {
		t.Fatalf("code = %s", code)
	}
}

func TestUpdatePrepareRejectsMissingAssets(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	// 只有 zip，没有 SHA256SUMS：发布不成对，必须拒。
	f.serveRelease(t, "v0.9.0", map[string][]byte{"TermDeck-0.9.0-Windows-x64.zip": pkg})

	rec := f.prepare(t, 502)
	if code := errorCode(t, rec); code != "update_asset_missing" {
		t.Fatalf("code = %s", code)
	}
}

func TestUpdatePrepareRequiresLogin(t *testing.T) {
	f := newUpdateFixture(t)
	req := httptest.NewRequest("POST", "/api/update/prepare", nil)
	req.RemoteAddr = "192.0.2.21:12345"
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("anonymous prepare: want 401 got %d", rec.Code)
	}
}

func TestUpdateApplyRequiresPreparedPackage(t *testing.T) {
	f := newUpdateFixture(t)
	rec := f.do(t, "POST", "/api/update/apply", 409)
	if code := errorCode(t, rec); code != "update_not_prepared" {
		t.Fatalf("code = %s", code)
	}
}

// useFileStore 把服务端切换到「活连接 + 真实文件」的库：备份必须从活库取完整快照，
// 光有一个同名文件是测不出 WAL 场景的。
func useFileStore(t *testing.T, f *updateFixture, dbPath string) *store.Store {
	t.Helper()
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open file store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f.server.st = st
	return st
}

// insertProbeUser 往 users 表写一行，用来证明备份带的不只是空 schema。
func insertProbeUser(t *testing.T, st *store.Store, id, username string) {
	t.Helper()
	if _, err := st.DB().Exec(
		`INSERT INTO users(id,username,password_hash,created_at,updated_at) VALUES(?,?,?,?,?)`,
		id, username, "probe-hash", "2026-12-13T00:00:00Z", "2026-12-13T00:00:00Z",
	); err != nil {
		t.Fatalf("insert probe user: %v", err)
	}
}

// openBackup 只读打开备份库，读不到就直接判失败：备份的承诺是「能直接拿去恢复」。
func openBackup(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := openDatabaseReadOnly(path)
	if err != nil {
		t.Fatalf("open backup %s: %v", path, err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestUpdateApplyBacksUpDatabaseAndRequestsExit(t *testing.T) {
	f := newUpdateFixture(t)
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "termdeck.db")
	st := useFileStore(t, f, dbPath)
	insertProbeUser(t, st, "backup-probe", "probe")
	f.server.cfg.DBPath = dbPath

	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)
	f.prepare(t, 200)

	body := decodeBody(t, f.do(t, "POST", "/api/update/apply", 202))
	if body["accepted"] != true || body["version"] != "0.9.0" || body["restarting"] != true {
		t.Fatalf("apply body = %v", body)
	}

	// 备份必须是可直接打开的完整库：表数量与源库一致，并且能读到刚写的那一行。
	backup := filepath.Join(dataDir, "backup", "pre-0.9.0.db")
	wantTables, err := countTables(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	backupDB := openBackup(t, backup)
	gotTables, err := countTables(backupDB)
	if err != nil {
		t.Fatalf("read backup schema: %v", err)
	}
	if gotTables != wantTables {
		t.Fatalf("backup tables = %d, want %d", gotTables, wantTables)
	}
	for _, table := range []string{"users", "sessions"} {
		if ok, err := hasTable(backupDB, table); err != nil || !ok {
			t.Fatalf("backup missing table %s (ok=%v err=%v)", table, ok, err)
		}
	}
	var username string
	if err = backupDB.QueryRow(`SELECT username FROM users WHERE id=?`, "backup-probe").Scan(&username); err != nil {
		t.Fatalf("backup lost probe row: %v", err)
	}
	if username != "probe" {
		t.Fatalf("backup probe username = %q", username)
	}

	if !f.readPending(t).Apply {
		t.Fatal("pending.json apply flag not set")
	}
	if status := decodeBody(t, f.do(t, "GET", "/api/update/status", 200)); status["state"] != "applying" {
		t.Fatalf("status = %v", status)
	}

	select {
	case <-f.server.ExitRequested():
	case <-time.After(3 * time.Second):
		t.Fatal("engine did not request exit after applying update")
	}
	// 重复触发必须安全：main 只会 select 一次，但接口可能被重放。
	f.server.RequestExit()
}

// 回归用例：数据只在 WAL 里时（主库还是 4096 字节、sqlite_master 为空），
// 备份必须是完整可用快照——表与行都能从备份里读出来，且源库不被改动。
func TestUpdateBackupCapturesWALOnlySnapshot(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "termdeck.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	insertProbeUser(t, st, "wal-only", "wal-alice")

	// 前置条件：此刻主库还没 checkpoint，schema 与那行数据都只在 -wal 里。
	mainInfo, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	walInfo, err := os.Stat(dbPath + "-wal")
	if err != nil || walInfo.Size() == 0 {
		t.Fatalf("precondition: no non-empty WAL beside %s (err=%v)", dbPath, err)
	}
	if mainInfo.Size() > 8192 {
		t.Fatalf("precondition: main db already checkpointed (%d bytes)", mainInfo.Size())
	}
	t.Logf("WAL-only 前置条件：主库 %d 字节，-wal %d 字节", mainInfo.Size(), walInfo.Size())
	wantTables, err := countTables(st.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("源库表数量 = %d", wantTables)

	backup := filepath.Join(dataDir, "backup", "pre-0.9.0.db")
	if err = backupDatabase(st, dbPath, backup); err != nil {
		t.Fatalf("backupDatabase: %v", err)
	}

	// 只读打开备份：schema、表与那一行都必须真的在里面。
	backupDB := openBackup(t, backup)
	gotTables, err := countTables(backupDB)
	if err != nil {
		t.Fatalf("backup schema unreadable: %v", err)
	}
	if gotTables == 0 || gotTables != wantTables {
		t.Fatalf("backup tables = %d, want %d (0 means the WAL was lost)", gotTables, wantTables)
	}
	backupInfo, statErr := os.Stat(backup)
	if statErr != nil {
		t.Fatal(statErr)
	}
	t.Logf("备份库 %s：%d 字节，表数量 = %d", filepath.Base(backup), backupInfo.Size(), gotTables)
	for _, table := range []string{"users", "sessions"} {
		if ok, err := hasTable(backupDB, table); err != nil || !ok {
			t.Fatalf("backup missing table %s (ok=%v err=%v)", table, ok, err)
		}
	}
	var username string
	if err = backupDB.QueryRow(`SELECT username FROM users WHERE id=?`, "wal-only").Scan(&username); err != nil {
		t.Fatalf("backup lost WAL row: %v", err)
	}
	if username != "wal-alice" {
		t.Fatalf("backup username = %q", username)
	}
	t.Logf("从备份库只读读到 users.id=wal-only → %q", username)

	// 源库没被破坏：行还在、表结构没少，主库文件也还在。
	if got, err := countTables(st.DB()); err != nil || got != wantTables {
		t.Fatalf("source tables = %d, want %d (err=%v)", got, wantTables, err)
	}
	if err = st.DB().QueryRow(`SELECT username FROM users WHERE id=?`, "wal-only").Scan(&username); err != nil {
		t.Fatalf("source lost row after backup: %v", err)
	}
	if _, err = os.Stat(dbPath); err != nil {
		t.Fatalf("source db missing after backup: %v", err)
	}
}

// 自检必须拦住「只拷主库」的坏备份：4096 字节、0 张表的库不能冒充快照。
func TestUpdateBackupRejectsMainFileOnlyCopy(t *testing.T) {
	dataDir := t.TempDir()
	dbPath := filepath.Join(dataDir, "termdeck.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	insertProbeUser(t, st, "main-only", "main-alice")

	// 复刻故障：只复制主库文件（此刻 schema 还在 WAL 里）。
	raw, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 8192 {
		t.Fatalf("precondition: main db already checkpointed (%d bytes)", len(raw))
	}
	broken := filepath.Join(dataDir, "broken.db")
	if err = os.WriteFile(broken, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := countTables(openBackup(t, broken)); err != nil || got != 0 {
		t.Fatalf("precondition: broken copy should have 0 tables (got=%d err=%v)", got, err)
	}
	if err = verifyDatabaseBackup(st.DB(), broken); err == nil {
		t.Fatal("main-file-only copy must be rejected by backup verification")
	}
}

// 备份失败必须中止更新：不能把 pending.json 标成 applying，否则启动器会换文件却没备份。
func TestUpdateApplyAbortsWhenBackupFails(t *testing.T) {
	f := newUpdateFixture(t)
	dataDir := t.TempDir()
	// 库路径是一个目录：备份既拿不到活库文件，也不可能成功。
	badPath := filepath.Join(dataDir, "not-a-db")
	if err := os.MkdirAll(badPath, 0o700); err != nil {
		t.Fatal(err)
	}
	f.server.cfg.DBPath = badPath

	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)
	f.prepare(t, 200)

	rec := f.do(t, "POST", "/api/update/apply", 500)
	if code := errorCode(t, rec); code != "update_backup_failed" {
		t.Fatalf("code = %s", code)
	}
	if f.readPending(t).Apply {
		t.Fatal("pending.json must stay unapplied when backup fails")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "backup", "pre-0.9.0.db")); !os.IsNotExist(err) {
		t.Fatalf("failed backup must not leave a snapshot behind (err=%v)", err)
	}
	select {
	case <-f.server.ExitRequested():
		t.Fatal("engine must not exit when backup fails")
	default:
	}
}

func TestUpdateStatusIdleWithoutPending(t *testing.T) {
	f := newUpdateFixture(t)
	body := decodeBody(t, f.do(t, "GET", "/api/update/status", 200))
	if body["state"] != "idle" || body["version"] != "" || body["preparedAt"] != "" {
		t.Fatalf("status = %v", body)
	}
}

// 默认配置里的 DBPath 是相对路径（data/termdeck.db）：updates 根必须绝对化，
// 否则 pending.json 里的 staging 与启动器工作目录一旦不同就会指错地方。
func TestUpdateRootIsAbsoluteUnderDataDir(t *testing.T) {
	f := newAccountFixture(t)
	if !filepath.IsAbs(f.server.updateRoot) {
		t.Fatalf("updateRoot = %q, want absolute", f.server.updateRoot)
	}
	if filepath.Base(f.server.updateRoot) != "updates" {
		t.Fatalf("updateRoot = %q", f.server.updateRoot)
	}
	if filepath.Dir(f.server.updateRoot) != filepath.Dir(mustAbs(t, f.server.cfg.DBPath)) {
		t.Fatalf("updateRoot = %q is not beside DBPath %q", f.server.updateRoot, f.server.cfg.DBPath)
	}
}

func mustAbs(t *testing.T, path string) string {
	t.Helper()
	abs, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// —— 「检测更新」缓存与「准备更新」的协作 ——

// 检测结果还新鲜时，准备阶段必须复用它：一次「检测 + 准备」只该打一次上游。
func TestUpdatePrepareReusesFreshCheckCache(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	if body := decodeBody(t, f.do(t, "GET", "/api/update/check", 200)); body["cached"] != false {
		t.Fatalf("first check must hit upstream, cached = %v", body["cached"])
	}
	if got := f.feedHits.Load(); got != 1 {
		t.Fatalf("check upstream hits = %d, want 1", got)
	}

	if body := decodeBody(t, f.prepare(t, 200)); body["version"] != "0.9.0" {
		t.Fatalf("prepare body = %v", body)
	}
	if got := f.feedHits.Load(); got != 1 {
		t.Fatalf("prepare must reuse the fresh check result, upstream hits = %d, want 1", got)
	}
}

// 缓存过期后，准备阶段必须自己重新抓一次。
func TestUpdatePrepareFetchesWhenCheckCacheExpired(t *testing.T) {
	f := newUpdateFixture(t)
	f.server.updateCheckCache.ttl = 2 * time.Millisecond
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)

	f.do(t, "GET", "/api/update/check", 200)
	if got := f.feedHits.Load(); got != 1 {
		t.Fatalf("check upstream hits = %d, want 1", got)
	}
	time.Sleep(20 * time.Millisecond)
	f.prepare(t, 200)
	if got := f.feedHits.Load(); got != 2 {
		t.Fatalf("expired cache must make prepare refetch, upstream hits = %d, want 2", got)
	}
}

// —— status 的 lastError / stagedBytes ——

// writeLastErrorFile 在测试用的 updates 根下写一份启动器格式的失败记录。
func writeLastErrorFile(t *testing.T, f *updateFixture, rec map[string]any) {
	t.Helper()
	if err := os.MkdirAll(f.server.updateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(f.server.lastErrorPath(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// dirBytes 汇总目录下普通文件的字节数，用来独立核对 stagedBytes。
func dirBytes(t *testing.T, root string) int64 {
	t.Helper()
	var total int64
	err := filepath.WalkDir(root, func(_ string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			return infoErr
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return total
}

// 启动器回滚后写的 last-error.json 必须能被界面读到，超长 error 截断到 500 字符。
func TestUpdateStatusReportsLauncherLastError(t *testing.T) {
	f := newUpdateFixture(t)
	longErr := strings.Repeat("启动器失败细节", 200) // 1400 字符
	writeLastErrorFile(t, f, map[string]any{
		"stage":  "verify",
		"reason": "version_mismatch",
		"error":  longErr,
		"time":   "2026-12-13T00:00:00Z",
	})

	body := decodeBody(t, f.do(t, "GET", "/api/update/status", 200))
	if body["state"] != "idle" {
		t.Fatalf("state = %v", body["state"])
	}
	rec, ok := body["lastError"].(map[string]any)
	if !ok {
		t.Fatalf("lastError missing: %v", body)
	}
	if rec["stage"] != "verify" || rec["reason"] != "version_mismatch" || rec["time"] != "2026-12-13T00:00:00Z" {
		t.Fatalf("lastError = %v", rec)
	}
	text, _ := rec["error"].(string)
	runes := []rune(text)
	if len(runes) != 500 {
		t.Fatalf("error 应截断到 500 字符，实际 %d", len(runes))
	}
	if !strings.HasPrefix(longErr, text) {
		t.Fatal("截断后必须是原文前缀")
	}
}

// 失败记录缺失或损坏时 lastError 必须是 null：状态接口不能因为启动器的半截文件而报错。
func TestUpdateStatusLastErrorIsNullWhenMissingOrBroken(t *testing.T) {
	f := newUpdateFixture(t)
	if value, ok := decodeBody(t, f.do(t, "GET", "/api/update/status", 200))["lastError"]; !ok || value != nil {
		t.Fatalf("missing last-error.json must yield null, got %v", value)
	}

	if err := os.MkdirAll(f.server.updateRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.server.lastErrorPath(), []byte(`{"stage":"verify"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if value := decodeBody(t, f.do(t, "GET", "/api/update/status", 200))["lastError"]; value != nil {
		t.Fatalf("broken last-error.json must yield null, got %v", value)
	}
}

// stagedBytes 必须等于 staging 里真实落地的字节数，界面靠它显示「已下载多少」。
func TestUpdateStatusReportsStagedBytes(t *testing.T) {
	f := newUpdateFixture(t)
	pkg := zipFiles(t, standardPackageFiles(t, "0.9.0", store.SchemaVersion, "0.1.0"))
	_, assets := releaseAssets(t, "0.9.0", pkg, "")
	f.serveRelease(t, "v0.9.0", assets)
	f.prepare(t, 200)

	body := decodeBody(t, f.do(t, "GET", "/api/update/status", 200))
	got, ok := body["stagedBytes"].(float64)
	if !ok {
		t.Fatalf("stagedBytes missing: %v", body)
	}
	want := dirBytes(t, f.readPending(t).Staging)
	if want == 0 || int64(got) != want {
		t.Fatalf("stagedBytes = %v, want %d", body["stagedBytes"], want)
	}

	// idle 时没有 staging，必须是 0 而不是缺字段。
	empty := newUpdateFixture(t)
	if value := decodeBody(t, empty.do(t, "GET", "/api/update/status", 200))["stagedBytes"]; value != float64(0) {
		t.Fatalf("idle stagedBytes = %v, want 0", value)
	}
}
