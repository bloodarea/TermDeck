// update_cleanup.go：更新收尾——引擎启动后补同步「文档\」与「先看这里-使用说明.txt」，并清掉这次更新留下的安装包。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 这段逻辑必须留在引擎里：启动器（TermDeck.exe）不在自动更新范围内，写进启动器等于当前所有已安装用户
//     永远拿不到修复。时序上启动器换完 core\app\ 只删 pending.json，新引擎启动时 staging 一定还在。
//  2. 三重安全闸：安装形态（<root>\core\引擎 + <root>\app + 数据目录就是 <root>\data）、本版本残留目录存在、
//     条目是版本号形状且确实长得像本工程的安装包。任一不满足就原样返回——宁可少删，绝不误删。
//  3. 红线：pending.json / applied.json / last-error.json / data\backup\ / data\ 其它内容 / core\ / app\ /
//     TermDeck.exe / .cleanup.lock 一律不碰。清理只发生在 <root>\data\updates\ 内部。
//  4. 文档同步先完整复制到 `<名>.tmp-<随机>` 再 rename：中途失败时用户手上仍是完整的一套旧文档。
//  5. 版本纪律：只删「严格低于当前版本」的历史目录；等于当前版本的只清已知产物、目录非空就保留；
//     更高版本与 pending.json 记着的版本一律留给下一次应用——删掉尚未应用的包等于把用户刚下的更新丢掉。
package api

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	// updateAppliedName 是启动器在替换成功后写下的「最近一次已应用」记录。
	// 本文件只把它列为「绝不删除」的白名单，不解析内容。
	updateAppliedName = "applied.json"
	// updatePackageZipName 是发布资产里的完整安装包（下载到 <updates>\<版本>\package.zip）。
	updatePackageZipName = "package.zip"
	// updateCleanupDocsName / updateCleanupGuideName 是发行包根目录里「给人离线看」的两份东西。
	// 启动器按设计只替换 core\ 与 app\，所以它们会一直停在旧版本，必须由引擎收尾补齐。
	updateCleanupDocsName  = "文档"
	updateCleanupGuideName = "先看这里-使用说明.txt"
	// 复制限额：包本身已受下载/解压限额约束，这里再兜一层，防止异常 staging 把磁盘写满。
	updateCleanupMaxEntries   = 20000
	updateCleanupMaxBytes     = 512 << 20
	updateCleanupMaxFileBytes = 256 << 20
	// updateCleanupSuffixBytes 是临时名后缀的随机字节数（8 个十六进制字符）。
	updateCleanupSuffixBytes = 4
	// updateCleanupLockName 是 updates\ 下的跨进程收尾锁；mtime 早于 updateCleanupLockStaleAfter 视为残留锁。
	// 锁是文件而不是目录：版本目录遍历只认目录，状态文件判断只认 .json 结尾，两条都不会命中它。
	updateCleanupLockName       = ".cleanup.lock"
	updateCleanupLockStaleAfter = 10 * time.Minute
)

// updateCleanupReport 是一次收尾的完整事实：StartUpdateCleanup 用它写日志，测试逐项核对。
type updateCleanupReport struct {
	// Root 是推断出的安装根；UpdatesRoot 是 <root>\data\updates。
	Root        string
	Version     string
	UpdatesRoot string
	// Skipped 非空表示整体跳过（原因），此时一个文件都没有改动；这是最常见的正常结果。
	Skipped string
	// DocsSynced / GuideSynced 表示对应项真的被替换了；对应的 Error 记录失败原因（失败时保留原文件）。
	DocsSynced  bool
	DocsFiles   int
	DocsBytes   int64
	DocsError   string
	GuideSynced bool
	GuideError  string
	// RemovedFiles / RemovedDirs / RemovedBytes 是安装包清理的统计（不含文档同步的复制）。
	RemovedFiles int
	RemovedDirs  int
	RemovedBytes int64
	// Errors 收集清理阶段的非致命失败：被占用删不掉很常见，下次启动会再试一次。
	Errors []string
}

// updateCleanupPlan 是一次收尾的输入；除 suffix 外全部由启动现场填入，也让测试不必依赖真实安装目录。
type updateCleanupPlan struct {
	exePath string
	dbPath  string
	version string
	// suffix 生成临时文件/目录的随机后缀。生产用 newUpdateCleanupSuffix；
	// 测试注入固定值，才能构造「目标位置已被占用、替换必然失败」的现场。
	suffix func() string
}

// StartUpdateCleanup 在 HTTP 监听器起来之后异步执行一次更新收尾。
//
// 不阻塞启动：收尾只是磁盘整理与文档补齐，引擎早已能对外服务；
// 任何失败只写日志（用户在「日志」里能看到同步了什么、清掉了多少字节），绝不影响进程存活。
func (s *Server) StartUpdateCleanup() {
	go func() {
		// 收尾发生在启动路径上：任何意外都不允许把引擎带走。
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Warn("更新收尾异常终止，已忽略", "panic", rec)
			}
		}()
		exePath, err := os.Executable()
		if err != nil {
			s.log.Debug("更新收尾跳过：无法定位引擎可执行文件", "err", err)
			return
		}
		report := runUpdateCleanup(updateCleanupPlan{exePath: exePath, dbPath: s.cfg.DBPath, version: Version})
		// 跳过的原因故意只记 debug：「go run」「仓库内调试」每次启动都会走到这里，不该刷屏。
		if report.Skipped != "" {
			s.log.Debug("更新收尾跳过", "reason", report.Skipped)
			return
		}
		s.log.Info("更新收尾完成",
			"version", report.Version,
			"docsSynced", report.DocsSynced,
			"docsFiles", report.DocsFiles,
			"guideSynced", report.GuideSynced,
			"removedFiles", report.RemovedFiles,
			"removedBytes", report.RemovedBytes,
		)
		// 单条日志只报数量与原因，不回显整棵文件列表。
		if report.DocsError != "" {
			s.log.Warn("更新收尾：文档未同步，已保留原文档", "err", report.DocsError)
		}
		if report.GuideError != "" {
			s.log.Warn("更新收尾：使用说明未同步，已保留原文件", "err", report.GuideError)
		}
		for _, msg := range report.Errors {
			s.log.Warn("更新收尾：清理未完成，下次启动会重试", "err", msg)
		}
	}()
}

// runUpdateCleanup 执行一次收尾：补同步文档 → 清理安装包。返回报告而不返回 error，
// 是因为「跳过」与「部分失败」都必须落到日志里，而不是中断启动。
func runUpdateCleanup(plan updateCleanupPlan) updateCleanupReport {
	report := updateCleanupReport{Version: plan.version}
	if plan.suffix == nil {
		plan.suffix = newUpdateCleanupSuffix
	}
	root, updatesRoot, reason := installRootFrom(plan.exePath, plan.dbPath)
	if reason != "" {
		report.Skipped = reason
		return report
	}
	report.Root, report.UpdatesRoot = root, updatesRoot
	// 版本号会拼成目录名：脏值（带分隔符 / ..）一律不参与任何路径拼接。
	if !isVersionDirName(plan.version) {
		report.Skipped = "当前版本号不能用作目录名"
		return report
	}
	pkgDir := filepath.Join(updatesRoot, plan.version)
	// 最重要的安全闸门：没有「本版本」的残留就什么都不做。
	// 正常每次启动都走这一条——只有刚被启动器替换过的那一次才会留下目录。
	if info, err := os.Stat(pkgDir); err != nil || !info.IsDir() {
		report.Skipped = "没有本版本的更新残留"
		return report
	}

	// 用户双击两次会拉起两个引擎，它们会同时走到这里：抢不到锁就整体让路，
	// 绝不让两套清理交错（一边删 staging、一边拿它补文档）。
	lockPath, lockReason := acquireUpdateCleanupLock(updatesRoot)
	if lockReason != "" {
		report.Skipped = lockReason
		return report
	}
	defer releaseUpdateCleanupLock(lockPath)

	// 顺序不能反：清理会把 staging 一起删掉，文档必须先补。
	staging := filepath.Join(pkgDir, updateStagingName)
	if isDirPath(staging) {
		syncCleanupDocs(root, staging, plan.suffix, &report)
	}
	cleanupInstallPackages(updatesRoot, plan.version, &report)
	return report
}

// installRootFrom 推断安装根，并确认「这确实是一个发行包安装」；reason 非空表示不能收尾。
//
// 引擎固定布点在 <root>\core\termdeck-core.exe，所以安装根是 exe 目录的父目录。
// go run / go test 的临时二进制不满足下列任一条件，会被这里直接挡掉。
func installRootFrom(exePath, dbPath string) (root, updatesRoot, reason string) {
	exe := strings.TrimSpace(exePath)
	if exe == "" {
		return "", "", "无法定位引擎可执行文件"
	}
	exeDir := filepath.Dir(exe)
	root = filepath.Dir(exeDir)
	if !samePath(exeDir, filepath.Join(root, "core")) {
		return "", "", "引擎不在 <安装根>\\core 下"
	}
	// 数据目录必须正好是 <root>\data：用户用 TERMDECK_DB 指到别处时布局未定义，一律不碰。
	dbDir := filepath.Dir(strings.TrimSpace(dbPath))
	if strings.TrimSpace(dbPath) == "" || dbPath == ":memory:" {
		return "", "", "数据库不在安装根下"
	}
	if !samePath(dbDir, filepath.Join(root, "data")) {
		return "", "", "数据目录不在安装根下"
	}
	// 没有 app\ 就不是发行包布局（仓库内开发、直接跑 core 调试都属于这种情况）。
	if !isDirPath(filepath.Join(root, "app")) {
		return "", "", "安装根缺少 app 目录"
	}
	return root, filepath.Join(root, "data", "updates"), ""
}

// syncCleanupDocs 用 staging 里的两份东西补同步安装根；缺哪份就跳过哪份，绝不因此让整次收尾失败。
func syncCleanupDocs(root, staging string, suffix func() string, report *updateCleanupReport) {
	if src := filepath.Join(staging, updateCleanupDocsName); isDirPath(src) {
		files, bytes, err := replaceCleanupDir(src, filepath.Join(root, updateCleanupDocsName), suffix)
		if err != nil {
			report.DocsError = err.Error()
		} else {
			report.DocsSynced, report.DocsFiles, report.DocsBytes = true, files, bytes
		}
	}
	if src := filepath.Join(staging, updateCleanupGuideName); fileExists(src) {
		if err := replaceCleanupFile(src, filepath.Join(root, updateCleanupGuideName), suffix); err != nil {
			report.GuideError = err.Error()
		} else {
			report.GuideSynced = true
		}
	}
}

// replaceCleanupDir 用 src 目录整体替换 dest：先完整复制到 dest.tmp-<随机>，再把旧目录挪到
// dest.old-<随机>、换上新目录。任何一步失败都保留原 dest，并尽量把旧目录挪回原位。
func replaceCleanupDir(src, dest string, suffix func() string) (int, int64, error) {
	tmp := dest + ".tmp-" + suffix()
	files, bytes, err := copyCleanupTree(src, tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return 0, 0, err
	}
	backup := dest + ".old-" + suffix()
	moved := false
	if isDirPath(dest) {
		// Windows 上 rename 不能覆盖已存在的目录，只能先把旧的挪开。
		if err = os.Rename(dest, backup); err != nil {
			_ = os.RemoveAll(tmp)
			return 0, 0, fmt.Errorf("无法移走旧%s目录：%w", updateCleanupDocsName, err)
		}
		moved = true
	}
	if err = os.Rename(tmp, dest); err != nil {
		if moved {
			// 换上失败：把旧目录放回原处，用户至少还有完整的一套旧文档。
			_ = os.Rename(backup, dest)
		}
		_ = os.RemoveAll(tmp)
		return 0, 0, fmt.Errorf("无法启用新%s目录：%w", updateCleanupDocsName, err)
	}
	if moved {
		// 旧目录删不掉不算失败：它不影响新文档，下次收尾也不会再碰它。
		_ = os.RemoveAll(backup)
	}
	return files, bytes, nil
}

// replaceCleanupFile 用 src 原子替换 dest：先写同目录临时文件再 rename，替换过程中 dest 始终完整。
func replaceCleanupFile(src, dest string, suffix func() string) error {
	tmp := dest + ".tmp-" + suffix()
	// rename 成功后 tmp 已不存在，这里的删除对正常路径是无操作。
	defer func() { _ = os.Remove(tmp) }()
	if _, err := copyCleanupFile(src, tmp); err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		return fmt.Errorf("无法启用新的%s：%w", updateCleanupGuideName, err)
	}
	return nil
}

// copyCleanupTree 把 src 目录复制到 dst，返回文件数与字节数。
// 只接受目录与普通文件：符号链接、设备文件一律拒绝，避免把包里没校验过的东西带进安装根。
func copyCleanupTree(src, dst string) (int, int64, error) {
	files := 0
	var total int64
	err := filepath.WalkDir(src, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("%s 不是普通文件，已中止复制", rel)
		}
		files++
		if files > updateCleanupMaxEntries {
			return fmt.Errorf("文档条目数超过 %d", updateCleanupMaxEntries)
		}
		written, err := copyCleanupFile(path, target)
		if err != nil {
			return err
		}
		total += written
		if total > updateCleanupMaxBytes {
			return fmt.Errorf("文档总量超过 %d MiB", updateCleanupMaxBytes>>20)
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return files, total, nil
}

// copyCleanupFile 复制单个普通文件，返回写出的字节数。
// 文档是给人看的只读内容：落盘用 0600 / 目录 0700，与 data 目录下其它文件保持同一口径。
func copyCleanupFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	if err = os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	written, copyErr := io.Copy(out, io.LimitReader(in, updateCleanupMaxFileBytes+1))
	closeErr := out.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if written > updateCleanupMaxFileBytes {
		return 0, fmt.Errorf("%s 超过单文件上限", filepath.Base(src))
	}
	return written, nil
}

// cleanupInstallPackages 清理安装包残留，并按版本大小决定去留：
//   - 严格低于当前版本：确认长得像本工程的安装包后整个删掉（每更新一次就会多堆一份）；
//   - 等于当前版本：只删本工程写下的 staging / package.zip / SHA256SUMS，目录非空就保留；
//   - 高于当前版本、或 pending.json 记着的版本：原样保留，它们还没被应用。
//
// 目录名解析不出语义版本时同样跳过：宁可留一个占几 MB 的旧包，也绝不删掉用户还没装的新包。
func cleanupInstallPackages(updatesRoot, version string, report *updateCleanupReport) {
	pkgDir := filepath.Join(updatesRoot, version)
	// 文档没同步成功就必须留着 staging：它是下一次启动重试的唯一来源。
	keepStaging := report.DocsError != "" || report.GuideError != ""
	// 先按名字逐个删掉已知产物：报告与日志要能说清「删了什么」，而不是只报一个目录。
	for _, name := range []string{updatePackageZipName, updateChecksumsName} {
		removeCleanupPath(filepath.Join(pkgDir, name), report)
	}
	if keepStaging {
		report.Errors = append(report.Errors, "文档未同步，保留 staging 以便下次启动重试")
	} else {
		removeCleanupPath(filepath.Join(pkgDir, updateStagingName), report)
	}
	// 只删空目录：残留里还有不是我们写的东西（用户自己放的、异常中断留下的）就整目录留着。
	removeCleanupDirIfEmpty(pkgDir, report)

	if _, ok := parseVersion(version); !ok {
		// 当前版本号解析不了就分不清谁新谁旧：历史目录一律不动，只清本版本的已知产物。
		report.Errors = append(report.Errors, "当前版本号无法解析，跳过历史安装包清理")
		return
	}
	entries, err := os.ReadDir(updatesRoot)
	if err != nil {
		report.Errors = append(report.Errors, "无法读取更新目录："+err.Error())
		return
	}
	pendingVersion := cleanupPendingVersion(updatesRoot)
	for _, entry := range entries {
		name := entry.Name()
		// 状态文件、锁文件与其它条目一律不碰：pending.json 此刻多半已被启动器删掉，但代码不依赖这一点。
		if name == updateCleanupLockName || isUpdateStateFile(name) || !entry.IsDir() {
			continue
		}
		// 名字不像版本号，或就是本版本目录（上面已按「只清已知产物」处理过）。
		if !looksLikeVersionDirName(name) || name == version {
			continue
		}
		if pendingVersion != "" && name == pendingVersion {
			// 已 prepare 但还没应用：下一次更新还要用它，绝不能当历史残留清掉。
			continue
		}
		if _, ok := parseVersion(name); !ok {
			continue
		}
		if compareVersions(name, version) >= 0 {
			// 等于或高于当前版本：不是历史残留，保留给下一次应用。
			continue
		}
		dir := filepath.Join(updatesRoot, name)
		if !looksLikeInstallPackage(dir) {
			// 只是名字像版本号（用户自己建的目录）：不是我们写的安装包，绝不删。
			continue
		}
		removeCleanupPath(dir, report)
	}
}

// cleanupPendingVersion 读出 pending.json 里记录的版本；文件缺失或解析失败时返回空串，
// 此时调用方只看版本大小规则（pending.json 是启动器写的，收尾阶段通常已经不存在）。
func cleanupPendingVersion(updatesRoot string) string {
	raw, err := os.ReadFile(filepath.Join(updatesRoot, updatePendingName))
	if err != nil {
		return ""
	}
	var pending pendingUpdate
	if err = json.Unmarshal(raw, &pending); err != nil {
		return ""
	}
	version := strings.TrimSpace(pending.Version)
	if !isVersionDirName(version) {
		return ""
	}
	return version
}

// acquireUpdateCleanupLock 在 updates\ 下抢跨进程互斥锁，返回锁路径；reason 非空表示没抢到。
//
// 锁就是 .cleanup.lock 这个文件本身：O_CREATE|O_EXCL 保证两个进程里只有一个能建成。
// 残留锁（持有者被强杀、断电）不能把收尾永久卡死，所以 mtime 超过 10 分钟就视为陈旧并覆盖。
func acquireUpdateCleanupLock(updatesRoot string) (lockPath, reason string) {
	lockPath = filepath.Join(updatesRoot, updateCleanupLockName)
	for attempt := 0; attempt < 2; attempt++ {
		file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = file.Close()
			return lockPath, ""
		}
		if !os.IsExist(err) {
			// 目录不可写之类：这次收尾做不了，但也不该影响启动。
			return "", "无法创建收尾锁：" + err.Error()
		}
		info, statErr := os.Stat(lockPath)
		if statErr != nil {
			// 锁刚被持有者删掉：回到循环再抢一次。
			continue
		}
		if time.Since(info.ModTime()) < updateCleanupLockStaleAfter {
			return "", "另一个实例正在收尾"
		}
		// 陈旧锁：清掉后重试一次；删不掉说明别人刚好重新抢到，按「正在收尾」处理。
		if removeErr := os.Remove(lockPath); removeErr != nil {
			return "", "另一个实例正在收尾"
		}
	}
	return "", "另一个实例正在收尾"
}

// releaseUpdateCleanupLock 删除自己抢到的锁文件；删不掉也无妨，它 10 分钟后自然变成陈旧锁。
func releaseUpdateCleanupLock(lockPath string) {
	if lockPath != "" {
		_ = os.Remove(lockPath)
	}
}

// removeCleanupDirIfEmpty 只删除空目录：里面还有东西就原样保留（那不是我们写下的产物）。
func removeCleanupDirIfEmpty(path string, report *updateCleanupReport) {
	entries, err := os.ReadDir(path)
	if err != nil {
		if os.IsNotExist(err) {
			return
		}
		report.Errors = append(report.Errors, "无法读取 "+filepath.Base(path)+"："+err.Error())
		return
	}
	if len(entries) > 0 {
		return
	}
	if err = os.Remove(path); err != nil {
		report.Errors = append(report.Errors, "无法删除 "+filepath.Base(path)+"："+err.Error())
		return
	}
	report.RemovedDirs++
}

// removeCleanupPath 删除一个文件或目录，并把删掉的量累加进报告；删不掉的记进 Errors。
func removeCleanupPath(path string, report *updateCleanupReport) {
	if _, err := os.Lstat(path); err != nil {
		return
	}
	files, dirs, bytes := countCleanupTree(path)
	if err := os.RemoveAll(path); err != nil {
		report.Errors = append(report.Errors, "无法删除 "+filepath.Base(path)+"："+err.Error())
		return
	}
	report.RemovedFiles += files
	report.RemovedDirs += dirs
	report.RemovedBytes += bytes
}

// countCleanupTree 统计 path 下的文件数、目录数与字节数；path 本身是文件时按一个文件计。
func countCleanupTree(path string) (files, dirs int, bytes int64) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0, 0
	}
	if !info.IsDir() {
		if info.Mode().IsRegular() {
			return 1, 0, info.Size()
		}
		return 0, 0, 0
	}
	_ = filepath.WalkDir(path, func(_ string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // 读不到的子树按「没算进来」处理，不影响删除本身
		}
		if entry.IsDir() {
			dirs++
			return nil
		}
		if fileInfo, infoErr := entry.Info(); infoErr == nil && fileInfo.Mode().IsRegular() {
			files++
			bytes += fileInfo.Size()
		}
		return nil
	})
	return files, dirs, bytes
}

// isUpdateStateFile 是显式红线：updates 下的状态文件永远不删，
// 即使将来有人放宽了目录判断规则，也不会把 applied.json 一起带走。
func isUpdateStateFile(name string) bool {
	switch name {
	case updatePendingName, updateAppliedName, updateLastErrorName:
		return true
	}
	// 兜底：任何 json 都不是我们要删的安装包。
	return strings.HasSuffix(strings.ToLower(name), ".json")
}

// looksLikeVersionDirName 判断目录名像不像版本号：约定是「以数字开头且含 .」，
// 再叠一层 isVersionDirName（不得含分隔符、不得是 . / ..），两条都满足才算。
func looksLikeVersionDirName(name string) bool {
	if name == "" || name[0] < '0' || name[0] > '9' {
		return false
	}
	if !strings.Contains(name, ".") {
		return false
	}
	return isVersionDirName(name)
}

// looksLikeInstallPackage 确认目录确实像本工程写出来的安装包残留：
// 里面有 staging 目录、package.zip 或 SHA256SUMS 之一。这一步防的是「名字恰好像版本号」的用户目录被误删。
func looksLikeInstallPackage(dir string) bool {
	if isDirPath(filepath.Join(dir, updateStagingName)) {
		return true
	}
	for _, name := range []string{updatePackageZipName, updateChecksumsName} {
		if fileExists(filepath.Join(dir, name)) {
			return true
		}
	}
	return false
}

// isDirPath 报告路径是否为已存在的目录。
func isDirPath(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// samePath 比较两个路径是否指向同一位置：先绝对化 + Clean，Windows 上再忽略大小写。
func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return false
	}
	absA, absB = filepath.Clean(absA), filepath.Clean(absB)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(absA, absB)
	}
	return absA == absB
}

// newUpdateCleanupSuffix 生成 8 个十六进制字符的随机后缀，临时名不会撞上用户已有文件。
func newUpdateCleanupSuffix() string {
	raw := make([]byte, updateCleanupSuffixBytes)
	if _, err := rand.Read(raw); err != nil {
		// crypto/rand 失败极罕见：退回时间戳。临时名可预测好过让收尾整体失败。
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(raw)
}
