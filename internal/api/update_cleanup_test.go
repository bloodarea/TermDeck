// update_cleanup_test.go：更新收尾的契约测试——用 t.TempDir() 造假安装根，绝不碰真实安装目录。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 「跳过」用例必须比对整棵树的内容哈希：任何一处被改动都说明安全闸失效，而这正是本次修复的重点。
//  2. 造「文档替换失败」不能靠只读属性（Windows 上对目录无效），改用固定后缀把临时路径占成普通文件：
//     MkdirAll 必然报 ENOTDIR，替换流程在动旧文档之前就失败——这恰好是最需要验证的分支。
//  3. 锁用例靠 os.Chtimes 造陈旧锁（新建文件的 mtime 永远是「现在」，只写内容骗不过 10 分钟门槛）。
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// cleanupFixture 是一个假安装根：目录结构照抄发行包（core / app / 文档 / 说明 / data），
// 并带上「刚被启动器替换过、安装包还没清」的 updates 现场。
type cleanupFixture struct {
	root    string
	exePath string
	dbPath  string
	version string
}

// newCleanupFixture 造完整现场：本版本残留（staging + package.zip + SHA256SUMS）、两个历史版本残留、
// 三个状态文件，以及几个「名字像版本号」的无关条目（用来证明不会误删）。
func newCleanupFixture(t *testing.T) *cleanupFixture {
	t.Helper()
	root := t.TempDir()
	f := &cleanupFixture{
		root:    root,
		exePath: filepath.Join(root, "core", "termdeck-core.exe"),
		dbPath:  filepath.Join(root, "data", "termdeck.db"),
		version: "0.1.0-alpha.5",
	}
	writeTestFile(t, f.exePath, "engine-binary")
	writeTestFile(t, filepath.Join(root, "TermDeck.exe"), "launcher-binary")
	writeTestFile(t, filepath.Join(root, "app", "index.html"), "<html>new ui</html>")
	writeTestFile(t, filepath.Join(root, "version.json"), `{"version":"0.1.0-alpha.5"}`)
	// 旧文档与旧说明：启动器只换 core\ 与 app\，它们会一直停在上一版。
	writeTestFile(t, filepath.Join(root, "文档", "旧版说明.md"), "old-doc")
	writeTestFile(t, filepath.Join(root, "文档", "images", "old.png"), "old-image")
	writeTestFile(t, filepath.Join(root, "先看这里-使用说明.txt"), "old-guide")
	// 用户数据：收尾绝不允许碰到。
	writeTestFile(t, f.dbPath, "db")
	writeTestFile(t, filepath.Join(root, "data", "backup", "pre-0.1.0-alpha.4.db"), "backup-db")
	writeTestFile(t, filepath.Join(root, "data", "local", "notes.txt"), "user-file")

	updates := filepath.Join(root, "data", "updates")
	// 本版本残留：正是那次真机事故的现场（package.zip + staging + SHA256SUMS）。
	writeTestFile(t, filepath.Join(updates, f.version, "package.zip"), strings.Repeat("z", 4096))
	writeTestFile(t, filepath.Join(updates, f.version, "SHA256SUMS"), "sums")
	writeTestFile(t, filepath.Join(updates, f.version, "staging", "version.json"), `{"version":"0.1.0-alpha.5"}`)
	writeTestFile(t, filepath.Join(updates, f.version, "staging", "文档", "使用手册.md"), "new-doc")
	writeTestFile(t, filepath.Join(updates, f.version, "staging", "文档", "images", "new.png"), "new-image")
	writeTestFile(t, filepath.Join(updates, f.version, "staging", "先看这里-使用说明.txt"), "new-guide")
	writeTestFile(t, filepath.Join(updates, f.version, "staging", "core", "termdeck-core.exe"), "staged-engine")
	writeTestFile(t, filepath.Join(updates, f.version, "staging", "app", "index.html"), "<html>staged ui</html>")
	// 历史版本残留：每更新一次就会多堆一份，必须一起清掉。
	writeTestFile(t, filepath.Join(updates, "0.1.0-alpha.4", "package.zip"), "old-zip")
	writeTestFile(t, filepath.Join(updates, "0.1.0-alpha.4", "staging", "core", "termdeck-core.exe"), "old-engine")
	writeTestFile(t, filepath.Join(updates, "0.1.1-alpha.1", "SHA256SUMS"), "old-sums")
	// 状态文件与「名字像版本号」的无关条目：一个都不许动。
	writeTestFile(t, filepath.Join(updates, "pending.json"), `{"apply":true}`)
	writeTestFile(t, filepath.Join(updates, "applied.json"), `{"version":"0.1.0-alpha.5"}`)
	writeTestFile(t, filepath.Join(updates, "last-error.json"), `{"stage":"verify"}`)
	writeTestFile(t, filepath.Join(updates, "2026.12.12-logs", "app.log"), "logs")
	writeTestFile(t, filepath.Join(updates, "0.1.0-alpha.9.zip"), "not-a-dir")
	return f
}

// run 用 fixture 的默认输入跑一次收尾。
func (f *cleanupFixture) run(t *testing.T) updateCleanupReport {
	t.Helper()
	return runUpdateCleanup(updateCleanupPlan{exePath: f.exePath, dbPath: f.dbPath, version: f.version})
}

// updatesDir 是 fixture 里的 updates 根。
func (f *cleanupFixture) updatesDir() string { return filepath.Join(f.root, "data", "updates") }

// —— 小工具 ——

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", path, err)
	}
	return string(raw)
}

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("缺少 %s：%v", path, err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("%s 仍然存在，应已被清理", path)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat %s 失败：%v", path, err)
	}
}

// dirNames 列出目录下的名字（已排序）。
func dirNames(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatalf("readdir %s: %v", path, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	sort.Strings(names)
	return names
}

// treeSignature 给出整棵树 path→类型+内容摘要 的快照，用来证明「一个字节都没动」。
func treeSignature(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		key := filepath.ToSlash(rel)
		if entry.IsDir() {
			out[key] = "dir"
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		out[key] = "file:" + hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("遍历 %s 失败：%v", root, err)
	}
	return out
}

// sameTree 比较两份签名，不同处只报前几项，避免失败信息刷屏。
func sameTree(t *testing.T, want, got map[string]string) {
	t.Helper()
	diff := make([]string, 0, 8)
	for key, value := range want {
		if got[key] != value {
			diff = append(diff, key)
		}
	}
	for key := range got {
		if _, ok := want[key]; !ok {
			diff = append(diff, key)
		}
	}
	if len(diff) == 0 {
		return
	}
	sort.Strings(diff)
	if len(diff) > 8 {
		diff = diff[:8]
	}
	t.Fatalf("目录树被改动（共 %d 处，列出前 8 处）：%v", len(diff), diff)
}

// assertNoLeftoverTemp 确认安装根没有 文档.tmp-* / 文档.old-* 之类的中间产物。
func assertNoLeftoverTemp(t *testing.T, root string) {
	t.Helper()
	for _, name := range dirNames(t, root) {
		if strings.Contains(name, ".tmp-") || strings.Contains(name, ".old-") {
			t.Fatalf("安装根残留中间产物 %q", name)
		}
	}
}

// —— 用例 ——

// TestUpdateCleanupSyncsDocsAndRemovesPackages 是主用例：补同步文档 + 清掉本版本与历史版本安装包。
func TestUpdateCleanupSyncsDocsAndRemovesPackages(t *testing.T) {
	f := newCleanupFixture(t)
	report := f.run(t)
	if report.Skipped != "" {
		t.Fatalf("不应跳过，reason=%q", report.Skipped)
	}

	// 1) 文档被整体替换成 staging 里的新版：旧文件不残留，新文件（含子目录）在。
	if !report.DocsSynced || report.DocsFiles != 2 || report.DocsBytes == 0 {
		t.Fatalf("文档同步结果异常：synced=%v files=%d bytes=%d err=%q", report.DocsSynced, report.DocsFiles, report.DocsBytes, report.DocsError)
	}
	if got := mustRead(t, filepath.Join(f.root, "文档", "使用手册.md")); got != "new-doc" {
		t.Fatalf("文档内容 = %q, want new-doc", got)
	}
	if got := mustRead(t, filepath.Join(f.root, "文档", "images", "new.png")); got != "new-image" {
		t.Fatalf("文档图片 = %q, want new-image", got)
	}
	mustNotExist(t, filepath.Join(f.root, "文档", "旧版说明.md"))
	// 2) 使用说明也被替换。
	if !report.GuideSynced {
		t.Fatalf("使用说明应被同步，err=%q", report.GuideError)
	}
	if got := mustRead(t, filepath.Join(f.root, "先看这里-使用说明.txt")); got != "new-guide" {
		t.Fatalf("使用说明 = %q, want new-guide", got)
	}
	assertNoLeftoverTemp(t, f.root)

	// 3) 本版本安装包全部清掉，连空壳目录都不留。
	pkgDir := filepath.Join(f.updatesDir(), f.version)
	for _, path := range []string{
		filepath.Join(pkgDir, "staging"),
		filepath.Join(pkgDir, "package.zip"),
		filepath.Join(pkgDir, "SHA256SUMS"),
		pkgDir,
	} {
		mustNotExist(t, path)
	}
	// 4) 历史版本目录清掉，但「比当前版本新」的目录必须原样留着（用户已 prepare，还没应用）。
	mustNotExist(t, filepath.Join(f.updatesDir(), "0.1.0-alpha.4"))
	if got := mustRead(t, filepath.Join(f.updatesDir(), "0.1.1-alpha.1", "SHA256SUMS")); got != "old-sums" {
		t.Fatalf("更高版本安装包被改动：%q, want old-sums", got)
	}
	// 清理统计只应包含本版本 8 个文件与更低版本 2 个文件；更高版本的一个字节都不算进来。
	if report.RemovedFiles != 10 || report.RemovedBytes < 4096 {
		t.Fatalf("清理统计异常：files=%d bytes=%d", report.RemovedFiles, report.RemovedBytes)
	}
	// updates 下只剩状态文件与「名字像版本号但与本工程无关」的条目。
	want := []string{"0.1.0-alpha.9.zip", "0.1.1-alpha.1", "2026.12.12-logs", "applied.json", "last-error.json", "pending.json"}
	if got := dirNames(t, f.updatesDir()); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("updates 剩余条目 = %v, want %v", got, want)
	}
	if got := mustRead(t, filepath.Join(f.updatesDir(), "applied.json")); got != `{"version":"0.1.0-alpha.5"}` {
		t.Fatalf("applied.json 被改动：%q", got)
	}
	if got := mustRead(t, filepath.Join(f.updatesDir(), "last-error.json")); got != `{"stage":"verify"}` {
		t.Fatalf("last-error.json 被改动：%q", got)
	}
	if got := mustRead(t, filepath.Join(f.updatesDir(), "2026.12.12-logs", "app.log")); got != "logs" {
		t.Fatalf("非安装包目录被改动：%q", got)
	}

	// 5) 用户数据与运行组件一个字节都没动：staging 里的 core/app 绝不能被搬进安装根。
	for path, wantBody := range map[string]string{
		filepath.Join(f.root, "core", "termdeck-core.exe"):              "engine-binary",
		filepath.Join(f.root, "app", "index.html"):                      "<html>new ui</html>",
		filepath.Join(f.root, "TermDeck.exe"):                           "launcher-binary",
		filepath.Join(f.root, "version.json"):                           `{"version":"0.1.0-alpha.5"}`,
		filepath.Join(f.root, "data", "termdeck.db"):                    "db",
		filepath.Join(f.root, "data", "backup", "pre-0.1.0-alpha.4.db"): "backup-db",
		filepath.Join(f.root, "data", "local", "notes.txt"):             "user-file",
	} {
		if got := mustRead(t, path); got != wantBody {
			t.Fatalf("%s 被改动：%q, want %q", path, got, wantBody)
		}
	}
}

// TestUpdateCleanupNoopWithoutVersionDir 验证最重要的安全闸门：没有本版本残留就一个字节都不动。
func TestUpdateCleanupNoopWithoutVersionDir(t *testing.T) {
	f := newCleanupFixture(t)
	// 模拟「这次启动不是更新后第一次启动」：残留已被上一次收尾清干净。
	if err := os.RemoveAll(filepath.Join(f.updatesDir(), f.version)); err != nil {
		t.Fatal(err)
	}
	before := treeSignature(t, f.root)
	report := f.run(t)
	if report.Skipped == "" {
		t.Fatalf("没有本版本残留时必须跳过，report=%+v", report)
	}
	if report.RemovedFiles != 0 || report.RemovedBytes != 0 {
		t.Fatalf("跳过时不应删除任何东西：files=%d bytes=%d", report.RemovedFiles, report.RemovedBytes)
	}
	sameTree(t, before, treeSignature(t, f.root))
}

// TestUpdateCleanupSkipsWithoutAppDir 验证「看起来不像安装目录」时整体跳过。
func TestUpdateCleanupSkipsWithoutAppDir(t *testing.T) {
	f := newCleanupFixture(t)
	if err := os.RemoveAll(filepath.Join(f.root, "app")); err != nil {
		t.Fatal(err)
	}
	before := treeSignature(t, f.root)
	report := f.run(t)
	if !strings.Contains(report.Skipped, "app") {
		t.Fatalf("跳过原因应指出缺少 app 目录，got %q", report.Skipped)
	}
	sameTree(t, before, treeSignature(t, f.root))
}

// TestUpdateCleanupSkipsOutsideInstallLayout 验证数据目录不在安装根下（TERMDECK_DB 指到别处、内存库）时跳过。
func TestUpdateCleanupSkipsOutsideInstallLayout(t *testing.T) {
	f := newCleanupFixture(t)
	before := treeSignature(t, f.root)
	for _, dbPath := range []string{filepath.Join(t.TempDir(), "termdeck.db"), ":memory:"} {
		report := runUpdateCleanup(updateCleanupPlan{exePath: f.exePath, dbPath: dbPath, version: f.version})
		if report.Skipped == "" {
			t.Fatalf("dbPath=%q 时必须跳过，report=%+v", dbPath, report)
		}
	}
	sameTree(t, before, treeSignature(t, f.root))
}

// TestUpdateCleanupWithoutDocsInStaging 验证 staging 里没有「文档」时同步环节不报错，其它清理照做。
func TestUpdateCleanupWithoutDocsInStaging(t *testing.T) {
	f := newCleanupFixture(t)
	staging := filepath.Join(f.updatesDir(), f.version, "staging")
	if err := os.RemoveAll(filepath.Join(staging, "文档")); err != nil {
		t.Fatal(err)
	}
	report := f.run(t)
	if report.DocsSynced || report.DocsError != "" {
		t.Fatalf("没有文档目录时应安静跳过：synced=%v err=%q", report.DocsSynced, report.DocsError)
	}
	// 旧文档原样保留（不能因为包里有新文档才更新，而是「没有就不动」）。
	if got := mustRead(t, filepath.Join(f.root, "文档", "旧版说明.md")); got != "old-doc" {
		t.Fatalf("旧文档被改动：%q", got)
	}
	mustNotExist(t, filepath.Join(f.root, "文档", "使用手册.md"))
	// 使用说明与清理不受影响。
	if !report.GuideSynced {
		t.Fatalf("使用说明应照常同步，err=%q", report.GuideError)
	}
	if got := mustRead(t, filepath.Join(f.root, "先看这里-使用说明.txt")); got != "new-guide" {
		t.Fatalf("使用说明 = %q, want new-guide", got)
	}
	mustNotExist(t, filepath.Join(f.updatesDir(), f.version))
	mustNotExist(t, filepath.Join(f.updatesDir(), "0.1.0-alpha.4"))
}

// TestUpdateCleanupKeepsDocsWhenReplaceFails 验证文档替换失败时保留原文档，并且不影响其它环节。
func TestUpdateCleanupKeepsDocsWhenReplaceFails(t *testing.T) {
	f := newCleanupFixture(t)
	// 固定后缀，并把临时路径占成一个普通文件：复制必然失败，而且是「动旧文档之前」就失败。
	const suffix = "fixed"
	writeTestFile(t, filepath.Join(f.root, "文档.tmp-"+suffix), "occupied")

	report := runUpdateCleanup(updateCleanupPlan{
		exePath: f.exePath,
		dbPath:  f.dbPath,
		version: f.version,
		suffix:  func() string { return suffix },
	})
	if report.DocsSynced || report.DocsError == "" {
		t.Fatalf("文档替换应失败且记录原因：synced=%v err=%q", report.DocsSynced, report.DocsError)
	}
	// 旧文档完整保留，不能被清空或只换了一半。
	if got := mustRead(t, filepath.Join(f.root, "文档", "旧版说明.md")); got != "old-doc" {
		t.Fatalf("旧文档被改动：%q", got)
	}
	if got := mustRead(t, filepath.Join(f.root, "文档", "images", "old.png")); got != "old-image" {
		t.Fatalf("旧文档图片被改动：%q", got)
	}
	mustNotExist(t, filepath.Join(f.root, "文档", "使用手册.md"))
	// 其余环节不受影响：说明同步成功，安装包照常清理。
	if !report.GuideSynced {
		t.Fatalf("使用说明应照常同步，err=%q", report.GuideError)
	}
	if got := mustRead(t, filepath.Join(f.root, "先看这里-使用说明.txt")); got != "new-guide" {
		t.Fatalf("使用说明 = %q, want new-guide", got)
	}
	// 文档没同步成功：staging 必须留着给下次启动重试，package.zip / SHA256SUMS 仍按计划删掉。
	pkgDir := filepath.Join(f.updatesDir(), f.version)
	mustExist(t, filepath.Join(pkgDir, "staging"))
	mustNotExist(t, filepath.Join(pkgDir, "package.zip"))
	mustNotExist(t, filepath.Join(pkgDir, "SHA256SUMS"))
	if !containsCleanupError(report, "保留 staging") {
		t.Fatalf("Errors 应说明保留 staging 以便重试，got %v", report.Errors)
	}
	if report.RemovedBytes == 0 {
		t.Fatal("安装包清理不应被文档同步失败拖累")
	}
}

// containsCleanupError 判断报告里是否有包含 sub 的失败说明。
func containsCleanupError(report updateCleanupReport, sub string) bool {
	for _, msg := range report.Errors {
		if strings.Contains(msg, sub) {
			return true
		}
	}
	return false
}

// TestUpdateCleanupKeepsNewerVersionIntact 锁住最重要的一条：比当前版本新的安装包一个字节都不能动。
func TestUpdateCleanupKeepsNewerVersionIntact(t *testing.T) {
	f := newCleanupFixture(t)
	newer := filepath.Join(f.updatesDir(), "0.1.1-alpha.1")
	before := treeSignature(t, newer)
	report := f.run(t)
	if report.Skipped != "" {
		t.Fatalf("不应跳过，reason=%q", report.Skipped)
	}
	// 逐字节未变：目录、文件名、内容全部一致。
	sameTree(t, before, treeSignature(t, newer))
	// 更低版本与本版本照常清理，证明「保留新版本」不是靠整体不动换来的。
	mustNotExist(t, filepath.Join(f.updatesDir(), "0.1.0-alpha.4"))
	mustNotExist(t, filepath.Join(f.updatesDir(), f.version))
}

// TestUpdateCleanupKeepsPendingVersionIntact 验证 pending.json 记着的版本即使更低也保留（它还没被应用）。
func TestUpdateCleanupKeepsPendingVersionIntact(t *testing.T) {
	f := newCleanupFixture(t)
	pendingDir := filepath.Join(f.updatesDir(), "0.1.0-alpha.4")
	writeTestFile(t, filepath.Join(f.updatesDir(), "pending.json"), `{"apply":true,"version":"0.1.0-alpha.4"}`)
	before := treeSignature(t, pendingDir)
	report := f.run(t)
	if report.Skipped != "" {
		t.Fatalf("不应跳过，reason=%q", report.Skipped)
	}
	sameTree(t, before, treeSignature(t, pendingDir))
	mustNotExist(t, filepath.Join(f.updatesDir(), f.version))
}

// TestUpdateCleanupKeepsUnmanagedFileInVersionDir 验证当前版本目录里还有别人的文件时整目录保留。
func TestUpdateCleanupKeepsUnmanagedFileInVersionDir(t *testing.T) {
	f := newCleanupFixture(t)
	pkgDir := filepath.Join(f.updatesDir(), f.version)
	writeTestFile(t, filepath.Join(pkgDir, "keep-me.txt"), "user-data")
	report := f.run(t)
	if report.Skipped != "" {
		t.Fatalf("不应跳过，reason=%q", report.Skipped)
	}
	// 目录还在，非本工程写下的文件原样保留。
	mustExist(t, pkgDir)
	if got := mustRead(t, filepath.Join(pkgDir, "keep-me.txt")); got != "user-data" {
		t.Fatalf("keep-me.txt 被改动：%q", got)
	}
	// 已知产物照常清掉；历史版本照常删除。
	for _, name := range []string{updateStagingName, updatePackageZipName, updateChecksumsName} {
		mustNotExist(t, filepath.Join(pkgDir, name))
	}
	mustNotExist(t, filepath.Join(f.updatesDir(), "0.1.0-alpha.4"))
}

// TestUpdateCleanupOverwritesStaleLock 验证异常退出留下的旧锁不会把收尾永久卡死。
func TestUpdateCleanupOverwritesStaleLock(t *testing.T) {
	f := newCleanupFixture(t)
	lockPath := filepath.Join(f.updatesDir(), updateCleanupLockName)
	writeTestFile(t, lockPath, "stale-holder")
	stale := time.Now().Add(-11 * time.Minute)
	if err := os.Chtimes(lockPath, stale, stale); err != nil {
		t.Fatal(err)
	}
	report := f.run(t)
	if report.Skipped != "" {
		t.Fatalf("陈旧锁应被覆盖，不应跳过：reason=%q", report.Skipped)
	}
	// 收尾照常完成，锁文件由 defer 清掉。
	mustNotExist(t, lockPath)
	mustNotExist(t, filepath.Join(f.updatesDir(), f.version))
	mustNotExist(t, filepath.Join(f.updatesDir(), "0.1.0-alpha.4"))
	if got := mustRead(t, filepath.Join(f.root, "文档", "使用手册.md")); got != "new-doc" {
		t.Fatalf("陈旧锁下文档未同步：%q", got)
	}
}

// TestUpdateCleanupSkipsWhenLocked 验证另一个实例正在收尾时本进程整体让路，一个字节都不动。
func TestUpdateCleanupSkipsWhenLocked(t *testing.T) {
	f := newCleanupFixture(t)
	lockPath := filepath.Join(f.updatesDir(), updateCleanupLockName)
	writeTestFile(t, lockPath, "held-by-other-instance")
	before := treeSignature(t, f.root)
	report := f.run(t)
	if report.Skipped != "另一个实例正在收尾" {
		t.Fatalf("跳过原因 = %q, want 另一个实例正在收尾", report.Skipped)
	}
	if report.RemovedFiles != 0 || report.RemovedBytes != 0 || report.DocsSynced || report.GuideSynced {
		t.Fatalf("跳过时不应有任何动作：%+v", report)
	}
	// 树完全未变：别人的锁文件也不能被我们删掉。
	sameTree(t, before, treeSignature(t, f.root))
}
