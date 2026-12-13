// launcher_test 覆盖发行包布局校验与「引擎退出后接手自动更新」：读取 pending.json、替换 core/app、
// 校验新引擎版本，失败时回滚并留下 last-error.json。全部用假引擎与假探测，单测不真起进程。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// makePackage 造一个最小发行包目录，返回根目录。
func makePackage(t *testing.T, withCore, withApp bool) string {
	t.Helper()
	root := t.TempDir()
	if withCore {
		dir := filepath.Join(root, "core")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, coreName()), []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if withApp {
		dir := filepath.Join(root, "app")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestResolveLayoutOK(t *testing.T) {
	root := makePackage(t, true, true)
	core, app, err := resolveLayout(root)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := filepath.Join(root, "core", coreName()); core != want {
		t.Fatalf("core = %q, want %q", core, want)
	}
	if want := filepath.Join(root, "app"); app != want {
		t.Fatalf("app = %q, want %q", app, want)
	}
}

func TestResolveLayoutMissingCore(t *testing.T) {
	root := makePackage(t, false, true)
	_, _, err := resolveLayout(root)
	if err == nil || !strings.Contains(err.Error(), "core") {
		t.Fatalf("expect missing-core error, got %v", err)
	}
}

func TestResolveLayoutMissingApp(t *testing.T) {
	root := makePackage(t, true, false)
	_, _, err := resolveLayout(root)
	if err == nil || !strings.Contains(err.Error(), "app") {
		t.Fatalf("expect missing-app error, got %v", err)
	}
}

func TestSetDefaultKeepsExistingValue(t *testing.T) {
	t.Setenv("TERMDECK_WEB", `D:\custom\web`)
	setDefault("TERMDECK_WEB", `C:\should\not\win`)
	if got := os.Getenv("TERMDECK_WEB"); got != `D:\custom\web` {
		t.Fatalf("explicit env must win, got %q", got)
	}
	// 未设置的键会被填上
	os.Unsetenv("TERMDECK_LOCAL_ROOT")
	setDefault("TERMDECK_LOCAL_ROOT", `C:\pkg\data\local`)
	if got := os.Getenv("TERMDECK_LOCAL_ROOT"); got != `C:\pkg\data\local` {
		t.Fatalf("default not applied, got %q", got)
	}
}

// ---------------------------------------------------------------------------
// 自动更新测试用的夹具
// ---------------------------------------------------------------------------

const (
	oldCoreMark  = "old-core"
	oldUIMark    = "<html>old-ui</html>"
	newCoreMark  = "new-core"
	newUIMark    = "<html>new-ui</html>"
	targetVer    = "0.1.0-alpha.4"
	staleVersion = "0.1.0-alpha.3"
)

// staleManifest 是「装机后还没升级过」的安装根 version.json：
// 自动更新必须把它换成包里的版本，否则安装目录会一直报旧版本。
const staleManifest = `{"product":"TermDeck","version":"` + staleVersion + `","core":"core/termdeck-core.exe","ui":"app"}`

// fakeEngine 是假引擎进程：Done 由测试用 finish/Kill 关闭，不会真的拉起进程。
type fakeEngine struct {
	done   chan struct{}
	code   int
	killed bool
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{done: make(chan struct{})}
}

func (f *fakeEngine) Done() <-chan struct{} { return f.done }

func (f *fakeEngine) ExitCode() int {
	<-f.done
	return f.code
}

func (f *fakeEngine) Kill() {
	f.killed = true
	f.finish(1)
}

func (f *fakeEngine) finish(code int) {
	select {
	case <-f.done:
	default:
		f.code = code
		close(f.done)
	}
}

// makeUpdateRoot 造一个「已安装旧版本」的发行包：core/app 是旧内容，data 里有用户数据，
// 根目录还有一个 TermDeck.exe（自动更新绝不能碰它）。
func makeUpdateRoot(t *testing.T) (root, dataDir string) {
	t.Helper()
	root = t.TempDir()
	dataDir = filepath.Join(root, "data")
	for _, dir := range []string{filepath.Join(root, "core"), filepath.Join(root, "app"), dataDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(root, "TermDeck.exe"):      "launcher-binary",
		filepath.Join(root, "version.json"):      staleManifest,
		filepath.Join(root, "core", coreName()):  oldCoreMark,
		filepath.Join(root, "app", "index.html"): oldUIMark,
		filepath.Join(dataDir, "termdeck.db"):    "user-data",
		filepath.Join(dataDir, "vault.key"):      "vault-secret",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root, dataDir
}

// makeStaging 造一个解压好的新版本包，返回 staging 目录。
func makeStaging(t *testing.T) string {
	t.Helper()
	staging := t.TempDir()
	if err := os.MkdirAll(filepath.Join(staging, "core"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(staging, "app", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(staging, "TermDeck.exe"):                     "new-launcher-binary",
		filepath.Join(staging, "core", coreName()):                 newCoreMark,
		filepath.Join(staging, "app", "index.html"):                newUIMark,
		filepath.Join(staging, "app", "assets", "index-abc123.js"): "console.log('new')",
		filepath.Join(staging, "version.json"):                     `{"version":"` + targetVer + `"}`,
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return staging
}

// writePendingFile 写 data\updates\pending.json。
func writePendingFile(t *testing.T, dataDir string, p pendingUpdate) {
	t.Helper()
	dir := filepath.Join(dataDir, "updates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pending.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func newPending(staging string) pendingUpdate {
	return pendingUpdate{
		Apply:              true,
		Version:            targetVer,
		DataVersion:        3,
		MinLauncherVersion: "0.1.0",
		PackageSha256:      "0123456789abcdef",
		PreparedAt:         "2026-12-13T08:00:00Z",
		Staging:            staging,
		Components: map[string]string{
			"launcher": "TermDeck.exe",
			"core":     "core/" + coreName(),
			"ui":       "app",
		},
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(raw)
}

// manifestVersion 读取安装根 version.json 里的版本号（升级后必须等于目标版本）。
func manifestVersion(t *testing.T, path string) string {
	t.Helper()
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &manifest); err != nil {
		t.Fatalf("version.json invalid: %v", err)
	}
	return manifest.Version
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist (err=%v)", path, err)
	}
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s should exist: %v", path, err)
	}
}

func readLastError(t *testing.T, dataDir string) lastErrorRecord {
	t.Helper()
	raw, err := os.ReadFile(lastErrorPath(dataDir))
	if err != nil {
		t.Fatalf("last-error.json missing: %v", err)
	}
	var rec lastErrorRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatalf("last-error.json invalid: %v", err)
	}
	return rec
}

// fastTiming 把校验窗口压到毫秒级，测试不必真等 20 秒。
func fastTiming() verifyTiming {
	return verifyTiming{total: 40 * time.Millisecond, every: time.Millisecond}
}

// ---------------------------------------------------------------------------
// 用例
// ---------------------------------------------------------------------------

// 没有 pending.json 时必须维持现状：不动一个文件、不启动引擎（由调用方按原逻辑启动）。
func TestApplyPendingWithoutPendingKeepsEverything(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	before := readFile(t, filepath.Join(root, "core", coreName()))

	launches := 0
	launch := func() (engineProc, error) {
		launches++
		return newFakeEngine(), nil
	}
	res, err := applyPending(root, dataDir, defaultListen, launch, func(string) (string, error) {
		return targetVer, nil
	}, fastTiming())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Pending != nil || res.Engine != nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	if launches != 0 {
		t.Fatalf("engine must not be started without pending, launched %d times", launches)
	}
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != before {
		t.Fatalf("core changed unexpectedly: %q", got)
	}
	mustNotExist(t, appliedPath(dataDir))
	mustNotExist(t, lastErrorPath(dataDir))
}

// apply=false 按「没有更新」处理，绝不动文件。
func TestApplyPendingIgnoresApplyFalse(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	staging := makeStaging(t)
	pending := newPending(staging)
	pending.Apply = false
	writePendingFile(t, dataDir, pending)

	launches := 0
	_, err := applyPending(root, dataDir, defaultListen, func() (engineProc, error) {
		launches++
		return newFakeEngine(), nil
	}, func(string) (string, error) { return targetVer, nil }, fastTiming())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if launches != 0 {
		t.Fatalf("engine must not be started, launched %d times", launches)
	}
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != oldCoreMark {
		t.Fatalf("core must stay old, got %q", got)
	}
	mustExist(t, pendingPath(dataDir))
	mustNotExist(t, appliedPath(dataDir))
}

// 引擎写 pending.json 写到一半就被结束：内容解析不了时按「没有更新」处理，不换半套文件。
func TestApplyPendingIgnoresCorruptPending(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	dir := filepath.Join(dataDir, "updates")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pendingPath(dataDir), []byte(`{"apply":true,"vers`), 0o644); err != nil {
		t.Fatal(err)
	}

	launches := 0
	_, err := applyPending(root, dataDir, defaultListen, func() (engineProc, error) {
		launches++
		return newFakeEngine(), nil
	}, func(string) (string, error) { return targetVer, nil }, fastTiming())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if launches != 0 {
		t.Fatalf("engine must not be started, launched %d times", launches)
	}
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != oldCoreMark {
		t.Fatalf("core must stay old, got %q", got)
	}
}

// 替换成功：core/app 换成 staging 内容、.prev 在生效前留存、pending 删除、applied.json 写出。
func TestApplyPendingReplacesComponentsAndRecordsApplied(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	staging := makeStaging(t)
	writePendingFile(t, dataDir, newPending(staging))

	engine := newFakeEngine()
	launches := 0
	launch := func() (engineProc, error) {
		launches++
		return engine, nil
	}
	// 版本探测发生在替换之后、清理 .prev 之前：这里正好观察备份是否留存。
	var prevSnapshot [2]string
	probe := func(listen string) (string, error) {
		if listen != defaultListen {
			t.Errorf("probe got listen %q", listen)
		}
		prevSnapshot[0] = readFile(t, filepath.Join(root, "core.prev", coreName()))
		prevSnapshot[1] = readFile(t, filepath.Join(root, "app.prev", "index.html"))
		return targetVer, nil
	}

	res, err := applyPending(root, dataDir, defaultListen, launch, probe, fastTiming())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Pending == nil || res.Engine != engine {
		t.Fatalf("unexpected result: pending=%+v engine=%v", res.Pending, res.Engine)
	}
	if launches != 1 {
		t.Fatalf("want exactly one launch, got %d", launches)
	}

	// core/app 已换成新内容，连带新增文件。
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != newCoreMark {
		t.Fatalf("core = %q, want %q", got, newCoreMark)
	}
	if got := readFile(t, filepath.Join(root, "app", "index.html")); got != newUIMark {
		t.Fatalf("app = %q, want %q", got, newUIMark)
	}
	mustExist(t, filepath.Join(root, "app", "assets", "index-abc123.js"))

	// 安装根 version.json 必须跟着 core/app 一起换新，否则界面/用户看到的版本号会落伍。
	if got := manifestVersion(t, filepath.Join(root, "version.json")); got != targetVer {
		t.Fatalf("root version.json = %q, want %q", got, targetVer)
	}
	mustNotExist(t, filepath.Join(root, "version.json.prev"))

	// 生效前的备份留存了旧内容（探测回调里抓到的快照）。
	if prevSnapshot[0] != oldCoreMark || prevSnapshot[1] != oldUIMark {
		t.Fatalf("prev snapshot = %v, want old core/ui", prevSnapshot)
	}
	// 校验通过后备份被清掉。
	mustNotExist(t, filepath.Join(root, "core.prev"))
	mustNotExist(t, filepath.Join(root, "app.prev"))

	// pending 消费掉，applied.json 记录版本与校验和。
	mustNotExist(t, pendingPath(dataDir))
	raw, err := os.ReadFile(appliedPath(dataDir))
	if err != nil {
		t.Fatalf("applied.json missing: %v", err)
	}
	var applied appliedRecord
	if err := json.Unmarshal(raw, &applied); err != nil {
		t.Fatalf("applied.json invalid: %v", err)
	}
	if applied.Version != targetVer || applied.Sha256 != "0123456789abcdef" || applied.At == "" {
		t.Fatalf("unexpected applied record: %+v", applied)
	}

	// data 与 TermDeck.exe 一个字节都不许动。
	if got := readFile(t, filepath.Join(dataDir, "termdeck.db")); got != "user-data" {
		t.Fatalf("data/termdeck.db changed: %q", got)
	}
	if got := readFile(t, filepath.Join(dataDir, "vault.key")); got != "vault-secret" {
		t.Fatalf("data/vault.key changed: %q", got)
	}
	if got := readFile(t, filepath.Join(root, "TermDeck.exe")); got != "launcher-binary" {
		t.Fatalf("TermDeck.exe changed: %q", got)
	}
}

// 版本不符：结束新引擎、把 .prev 换回、写 last-error.json（reason=version_mismatch），再拉起旧版本。
func TestApplyPendingVersionMismatchRollsBack(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	staging := makeStaging(t)
	writePendingFile(t, dataDir, newPending(staging))

	newEngine, oldEngine := newFakeEngine(), newFakeEngine()
	launches := 0
	launch := func() (engineProc, error) {
		launches++
		if launches == 1 {
			return newEngine, nil
		}
		return oldEngine, nil
	}
	// 引擎起来了但报的是旧版本：必须判为 version_mismatch。
	probe := func(string) (string, error) { return staleVersion, nil }

	res, err := applyPending(root, dataDir, defaultListen, launch, probe, fastTiming())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Pending == nil || res.Engine != oldEngine {
		t.Fatalf("want rollback relaunch, got pending=%+v engine=%v", res.Pending, res.Engine)
	}
	if launches != 2 {
		t.Fatalf("want 2 launches (new + old), got %d", launches)
	}
	if !newEngine.killed {
		t.Fatal("mismatched engine must be killed before rollback")
	}

	// 旧内容回来了，新目录里的新文件不能残留。
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != oldCoreMark {
		t.Fatalf("core = %q, want old core", got)
	}
	if got := readFile(t, filepath.Join(root, "app", "index.html")); got != oldUIMark {
		t.Fatalf("app = %q, want old ui", got)
	}
	if got := manifestVersion(t, filepath.Join(root, "version.json")); got != staleVersion {
		t.Fatalf("root version.json = %q, want rollback to %q", got, staleVersion)
	}
	mustNotExist(t, filepath.Join(root, "app", "assets", "index-abc123.js"))
	mustNotExist(t, filepath.Join(root, "core.prev"))
	mustNotExist(t, filepath.Join(root, "app.prev"))

	rec := readLastError(t, dataDir)
	if rec.Reason != "version_mismatch" {
		t.Fatalf("reason = %q, want version_mismatch", rec.Reason)
	}
	if rec.Stage != "verify" || rec.Error == "" || rec.Time == "" {
		t.Fatalf("last-error must carry stage/error/time, got %+v", rec)
	}
	// 更新没生效：applied.json 已经撤回，pending 已消费（不会被反复应用）。
	mustNotExist(t, appliedPath(dataDir))
	mustNotExist(t, pendingPath(dataDir))
	if got := readFile(t, filepath.Join(root, "TermDeck.exe")); got != "launcher-binary" {
		t.Fatalf("TermDeck.exe changed: %q", got)
	}
}

// 新引擎在校验窗口内退出：判为 start_failed 并回滚。
func TestApplyPendingStartFailedRollsBack(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	staging := makeStaging(t)
	writePendingFile(t, dataDir, newPending(staging))

	dead := newFakeEngine()
	dead.finish(2) // 一启动就崩
	oldEngine := newFakeEngine()
	launches := 0
	launch := func() (engineProc, error) {
		launches++
		if launches == 1 {
			return dead, nil
		}
		return oldEngine, nil
	}

	res, err := applyPending(root, dataDir, defaultListen, launch, func(string) (string, error) {
		return "", os.ErrDeadlineExceeded
	}, fastTiming())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Engine != oldEngine {
		t.Fatalf("want old engine relaunched, got %v", res.Engine)
	}
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != oldCoreMark {
		t.Fatalf("core = %q, want old core", got)
	}
	if rec := readLastError(t, dataDir); rec.Reason != "start_failed" {
		t.Fatalf("reason = %q, want start_failed", rec.Reason)
	}
}

// staging 缺核心目录：一个文件都不动，报错并以 validate 阶段写 last-error。
func TestApplyPendingMissingStagingCoreKeepsFiles(t *testing.T) {
	root, dataDir := makeUpdateRoot(t)
	staging := makeStaging(t)
	// 删掉 staging\core，模拟残缺的更新包。
	if err := os.RemoveAll(filepath.Join(staging, "core")); err != nil {
		t.Fatal(err)
	}
	writePendingFile(t, dataDir, newPending(staging))

	launches := 0
	_, err := applyPending(root, dataDir, defaultListen, func() (engineProc, error) {
		launches++
		return newFakeEngine(), nil
	}, func(string) (string, error) { return targetVer, nil }, fastTiming())
	if err == nil || !strings.Contains(err.Error(), "core") {
		t.Fatalf("expect missing-core error, got %v", err)
	}
	if launches != 0 {
		t.Fatalf("engine must not be started on invalid package, launched %d times", launches)
	}
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != oldCoreMark {
		t.Fatalf("core changed: %q", got)
	}
	if got := readFile(t, filepath.Join(root, "app", "index.html")); got != oldUIMark {
		t.Fatalf("app changed: %q", got)
	}
	mustNotExist(t, filepath.Join(root, "core.prev"))
	mustNotExist(t, filepath.Join(root, "app.prev"))
	mustNotExist(t, appliedPath(dataDir))
	mustExist(t, pendingPath(dataDir)) // 没应用就不消费，留给用户/引擎处理
	if rec := readLastError(t, dataDir); rec.Stage != "validate" {
		t.Fatalf("stage = %q, want validate", rec.Stage)
	}
}

// 真起过一半的替换被强行中断后，启动器要能把 .prev 换回来，避免整个安装变砖。
func TestHealInterruptedRestoresPrev(t *testing.T) {
	root, _ := makeUpdateRoot(t)
	// 模拟：core 已改名成 core.prev，但新目录没复制出来。
	if err := os.Rename(filepath.Join(root, "core"), filepath.Join(root, "core.prev")); err != nil {
		t.Fatal(err)
	}
	healInterrupted(root)
	if got := readFile(t, filepath.Join(root, "core", coreName())); got != oldCoreMark {
		t.Fatalf("core = %q, want old core", got)
	}
	mustNotExist(t, filepath.Join(root, "core.prev"))
}

// 中断也可能停在 version.json 的“先改名成 .prev、还没写新文件”之间：下次启动要能把旧清单换回来。
func TestHealInterruptedRestoresManifest(t *testing.T) {
	root, _ := makeUpdateRoot(t)
	live := filepath.Join(root, "version.json")
	if err := os.Rename(live, live+".prev"); err != nil {
		t.Fatal(err)
	}
	healInterrupted(root)
	if got := manifestVersion(t, live); got != staleVersion {
		t.Fatalf("version.json = %q, want %q", got, staleVersion)
	}
	mustNotExist(t, live+".prev")
}

// 根 version.json 无法落地时必须按既有 stageError 分类（copy）报错，不能静默漏装。
func TestReplaceFromStagingReportsManifestFailure(t *testing.T) {
	root, _ := makeUpdateRoot(t)
	live := filepath.Join(root, "version.json")
	// 用同名目录占住落点：rename 一定失败，正好验证失败分类。
	if err := os.Remove(live); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(live, 0o755); err != nil {
		t.Fatal(err)
	}

	err := replaceFromStaging(root, makeStaging(t))
	if err == nil {
		t.Fatal("expect version.json install error, got nil")
	}
	if stage := stageOf(err); stage != "copy" {
		t.Fatalf("stage = %q, want copy", stage)
	}
	if !strings.Contains(err.Error(), "version.json") {
		t.Fatalf("error should name version.json: %v", err)
	}
}

func TestHostForProbe(t *testing.T) {
	cases := map[string]string{
		"127.0.0.1:49467": "127.0.0.1:49467",
		"0.0.0.0:49467":   "127.0.0.1:49467",
		":49467":          "127.0.0.1:49467",
		"[::]:49467":      "127.0.0.1:49467",
	}
	for in, want := range cases {
		if got := hostForProbe(in); got != want {
			t.Fatalf("hostForProbe(%q) = %q, want %q", in, got, want)
		}
	}
}
