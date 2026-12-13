// update_prepare.go：自动更新的「准备」与「应用」——下载、校验、安全解压、落 pending.json，最后请求引擎退出。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 解压必须逐条校验：拒绝绝对路径/盘符/反斜杠开头/`..` 段/NUL/符号链接与设备文件，
//     再用 Clean+Rel 复核落点仍在 staging 内——只做其中一半检查的写法都能被绕过。
//  2. pending.json 只能用 `.tmp` + rename 原子落盘：启动器随时可能读它，读到半个 JSON 就换不了文件。
//  3. 引擎只负责「准备好并退出」；替换组件与回滚是启动器的事，本文件绝不碰正在运行的组件。
//  4. 失败路径必须清理 staging：半套文件留在磁盘上会被启动器误当成完整包。
package api

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"termdeck/internal/store"
)

const (
	// updatePackageSuffix 是发布资产里 Windows x64 完整包的名字特征（例如 TermDeck-0.2.0-Windows-x64.zip）。
	updatePackageSuffix = "Windows-x64.zip"
	// updateChecksumsName 是与 zip 成对上传的校验文件（GNU coreutils 格式）。
	updateChecksumsName = "SHA256SUMS"
	// updateZipLimit 限制安装包大小，updateSumsLimit 限制校验文件大小（读入内存）。
	updateZipLimit  = 200 << 20
	updateSumsLimit = 64 << 10
	// updateManifestLimit 限制包内 version.json 的大小。
	updateManifestLimit = 64 << 10
	// updateTotalTimeout 是「准备」阶段（查询发布源 + 下载 + 校验 + 解压）的总预算。
	updateTotalTimeout = 5 * time.Minute
	// 解压限额：条目数 / 解压总量 / 单文件大小。
	updateMaxEntries    = 20000
	updateMaxTotalBytes = 512 << 20
	updateMaxFileBytes  = 256 << 20
	// updateExitDelay 是 202 之后留出的响应缓冲，随后引擎退出、启动器接手替换。
	updateExitDelay = 300 * time.Millisecond

	updateManifestName  = "version.json"
	updateStagingName   = "staging"
	updatePendingName   = "pending.json"
	updateLastErrorName = "last-error.json"
	updateProductName   = "TermDeck"
	updatePlatformName  = "windows-x64"
	// updateLastErrorLimit 限制读取 last-error.json 的大小，防止异常文件把内存吃满。
	updateLastErrorLimit = 64 << 10
	// updateLastErrorErrorRunes 是回给界面的 error 文本上限（按字符，不按字节）。
	updateLastErrorErrorRunes = 500
)

// errUnsafePackage 表示包内条目越界或类型不允许；对外一律报 update_package_unsafe。
var errUnsafePackage = errors.New("update package is unsafe")

// errInvalidManifest 表示包清单缺失或字段不合法；对外一律报 update_manifest_invalid。
var errInvalidManifest = errors.New("update manifest is invalid")

// updateManifest 对应发布包根目录的 version.json（由 scripts/package-alpha.ps1 生成）。
// 组件字段是包内相对路径，`data` 永远不参与替换，因此这里只解析需要的三项。
type updateManifest struct {
	Product            string `json:"product"`
	Version            string `json:"version"`
	Channel            string `json:"channel"`
	Platform           string `json:"platform"`
	DataVersion        int    `json:"dataVersion"`
	MinLauncherVersion string `json:"minLauncherVersion"`
	Launcher           string `json:"launcher"`
	Core               string `json:"core"`
	UI                 string `json:"ui"`
	Data               string `json:"data"`
}

// updateComponents 是交给启动器的组件相对路径（相对 staging 根）。
type updateComponents struct {
	Launcher string `json:"launcher"`
	Core     string `json:"core"`
	UI       string `json:"ui"`
}

// pendingUpdate 是 data\updates\pending.json 的内容：启动器只认这个文件，不解析日志和 HTTP 响应。
type pendingUpdate struct {
	Apply              bool             `json:"apply"`
	Version            string           `json:"version"`
	DataVersion        int              `json:"dataVersion"`
	MinLauncherVersion string           `json:"minLauncherVersion"`
	PackageSha256      string           `json:"packageSha256"`
	PreparedAt         string           `json:"preparedAt"`
	Staging            string           `json:"staging"`
	Components         updateComponents `json:"components"`
}

// updateLastError 对应启动器回滚/校验失败时写的 data\updates\last-error.json。
// 字段与 cmd/launcher 的 lastErrorRecord 一一对应：这里只读不写，界面靠它知道「上次更新失败了」。
type updateLastError struct {
	Stage  string `json:"stage"`
	Reason string `json:"reason"`
	Error  string `json:"error"`
	Time   string `json:"time"`
}

// pendingPath 是「已准备好待应用」的状态文件路径。
func (s *Server) pendingPath() string { return filepath.Join(s.updateRoot, updatePendingName) }

// lastErrorPath 是启动器写下的「上次更新失败」记录路径。
func (s *Server) lastErrorPath() string { return filepath.Join(s.updateRoot, updateLastErrorName) }

// updateRootFor 给出数据目录下的 updates 根。启动器要靠 pending.json 找 staging，
// 所以这里统一绝对化：相对路径在启动器换目录后就会指错地方。
func updateRootFor(dbPath string) string {
	root := filepath.Join(filepath.Dir(dbPath), "updates")
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

// handleUpdatePrepare 下载并校验最新发布包，把它安全解压到 staging，然后原子写出 pending.json。
func (s *Server) handleUpdatePrepare(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), updateTotalTimeout)
	defer cancel()

	// 刚从「检测更新」拿到的结果还是新鲜的，就直接复用，省掉一次对未认证 GitHub API 的请求。
	// 这里不用 force：准备阶段只想要「最新的发布」，缓存足够新就没必要再问一遍。
	latest, _, _, err := s.latestRelease(ctx, false)
	if err != nil {
		writeErr(w, 502, "update_check_failed", err.Error())
		return
	}
	target := normalizeReleaseVersion(latest.TagName)
	if !isVersionDirName(target) {
		writeErr(w, 422, "update_not_available", "发布版本号无法用作本地目录名，已拒绝")
		return
	}
	if compareVersions(latest.TagName, Version) <= 0 {
		writeErr(w, 422, "update_not_available", "当前已是最新版本")
		return
	}

	// 同一时刻只允许一个下载/解压任务，避免两个请求同时写同一个包目录。
	if !s.updateBusy.CompareAndSwap(false, true) {
		writeErr(w, 409, "update_busy", "已有更新正在准备中，请稍候")
		return
	}
	defer s.updateBusy.Store(false)

	// 已经准备好同一版本（或正在应用）时不重复下载：要么先应用，要么等启动器接手后再说。
	if pending, readErr := readPending(s.pendingPath()); readErr == nil {
		if pending.Apply || pending.Version == target {
			writeErr(w, 409, "update_busy", "已有准备完成的更新，请先应用或重启")
			return
		}
	}

	zipAsset, sumsAsset := pickUpdateAssets(latest.Assets)
	if zipAsset == nil || sumsAsset == nil {
		writeErr(w, 502, "update_asset_missing", "发布缺少 Windows-x64 安装包或 SHA256SUMS 校验文件")
		return
	}

	pkgDir := filepath.Join(s.updateRoot, target)
	if err := os.RemoveAll(pkgDir); err != nil {
		writeErr(w, 500, "update_prepare_failed", "无法清理旧的更新目录，请检查数据目录权限")
		return
	}
	if err := os.MkdirAll(pkgDir, 0o700); err != nil {
		writeErr(w, 500, "update_prepare_failed", "无法创建更新目录，请检查数据目录权限")
		return
	}
	zipPath := filepath.Join(pkgDir, "package.zip")
	client := &http.Client{Timeout: updateTotalTimeout}
	sum, downloaded, err := fetchToFile(ctx, client, zipAsset.BrowserDownloadURL, zipPath, updateZipLimit)
	if err != nil {
		_ = os.RemoveAll(pkgDir)
		writeErr(w, 502, "update_download_failed", "下载更新包失败："+err.Error())
		return
	}
	sums, err := fetchBytes(ctx, client, sumsAsset.BrowserDownloadURL, updateSumsLimit)
	if err != nil {
		_ = os.RemoveAll(pkgDir)
		writeErr(w, 502, "update_download_failed", "下载校验文件失败："+err.Error())
		return
	}
	// 校验文件留在包目录里，出问题时可人工比对；它本身不是信任根，只是完整性提示。
	if err = os.WriteFile(filepath.Join(pkgDir, updateChecksumsName), sums, 0o600); err != nil {
		_ = os.RemoveAll(pkgDir)
		writeErr(w, 500, "update_prepare_failed", "无法写入校验文件，请检查数据目录权限")
		return
	}
	want, found := checksumFor(sums, zipAsset.Name)
	if !found {
		_ = os.Remove(zipPath)
		writeErr(w, 502, "update_checksum_mismatch", "SHA256SUMS 里没有这个安装包的记录，已删除下载文件")
		return
	}
	if !strings.EqualFold(want, sum) {
		_ = os.Remove(zipPath)
		writeErr(w, 502, "update_checksum_mismatch", "安装包校验失败（可能下载损坏或被改写），已删除下载文件")
		return
	}

	staging := filepath.Join(pkgDir, updateStagingName)
	if abs, absErr := filepath.Abs(staging); absErr == nil {
		staging = abs
	}
	if err = extractPackage(zipPath, staging); err != nil {
		_ = os.RemoveAll(staging)
		if errors.Is(err, errUnsafePackage) {
			writeErr(w, 502, "update_package_unsafe", "更新包结构不安全，已拒绝解压")
			return
		}
		writeErr(w, 500, "update_prepare_failed", "解压更新包失败，请检查磁盘空间")
		return
	}

	manifest, err := readUpdateManifest(staging)
	if err != nil {
		_ = os.RemoveAll(staging)
		writeErr(w, 502, "update_manifest_invalid", "更新包的 version.json 缺失或无法解析")
		return
	}
	// 产品 / 平台 / 版本三项是「装错包」的最后一道闸，任何一项不符都不允许落地。
	if manifest.Product != updateProductName || manifest.Platform != updatePlatformName || compareVersions(manifest.Version, target) != 0 {
		_ = os.RemoveAll(staging)
		writeErr(w, 502, "update_manifest_invalid", "更新包声明的产品、平台或版本与本机不匹配")
		return
	}

	components := updateComponents{Launcher: manifest.Launcher, Core: manifest.Core, UI: manifest.UI}
	launcherPath, okLauncher := stagedEntry(staging, components.Launcher, false)
	corePath, okCore := stagedEntry(staging, components.Core, false)
	uiPath, okUI := stagedEntry(staging, components.UI, true)
	if !okLauncher || !okCore || !okUI || !fileExists(launcherPath) || !fileExists(corePath) || !fileExists(filepath.Join(uiPath, "index.html")) {
		_ = os.RemoveAll(staging)
		writeErr(w, 502, "update_manifest_invalid", "更新包缺少必需组件（启动器 / 引擎 / 界面 index.html）")
		return
	}

	// 数据库结构不可降级：新包要求更高的 SchemaVersion 时只能人工带备份升级。
	if manifest.DataVersion > store.SchemaVersion {
		_ = os.RemoveAll(staging)
		writeErr(w, 422, "update_incompatible", "这个更新包要求更高的数据库结构版本，请下载完整安装包手动升级")
		return
	}
	// 独立安装直接跑引擎时 launcherVersion 为空：此时无法校验，只能如实告知「未校验」，不阻断。
	launcherVerified := strings.TrimSpace(s.launcherVersion) != ""
	if need := strings.TrimSpace(manifest.MinLauncherVersion); need != "" && launcherVerified && compareVersions(need, s.launcherVersion) > 0 {
		_ = os.RemoveAll(staging)
		writeErr(w, 422, "update_incompatible", "这个更新包要求更新的启动器（TermDeck.exe），请下载完整安装包")
		return
	}

	preparedAt := time.Now().UTC().Format(time.RFC3339)
	pending := pendingUpdate{
		Apply:              false,
		Version:            target,
		DataVersion:        manifest.DataVersion,
		MinLauncherVersion: manifest.MinLauncherVersion,
		PackageSha256:      sum,
		PreparedAt:         preparedAt,
		Staging:            staging,
		Components:         components,
	}
	if err = writePending(s.pendingPath(), pending); err != nil {
		_ = os.RemoveAll(staging)
		writeErr(w, 500, "update_prepare_failed", "更新状态写入失败，请检查数据目录权限")
		return
	}
	writeJSON(w, 200, map[string]any{
		"version":            target,
		"packageSha256":      sum,
		"packageBytes":       downloaded,
		"dataVersion":        manifest.DataVersion,
		"minLauncherVersion": manifest.MinLauncherVersion,
		"launcherVerified":   launcherVerified,
		"preparedAt":         preparedAt,
		"staging":            staging,
		"downloadBytes":      downloaded,
	})
}

// handleUpdateApply 备份数据库、把 pending.json 标记为「应用中」，随后请求引擎退出。
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	pending, err := readPending(s.pendingPath())
	if err != nil {
		writeErr(w, 409, "update_not_prepared", "没有准备好可应用的更新，请先准备")
		return
	}
	if pending.Apply {
		writeErr(w, 409, "update_busy", "更新已经在应用，请等待引擎退出")
		return
	}
	// 用户可能手工删了 staging，或磁盘被清理：此时宁可按「没准备好」处理，也不能让启动器换半套文件。
	if !pendingUsable(pending) {
		writeErr(w, 409, "update_not_prepared", "更新包已不完整，请重新准备")
		return
	}
	// pending.json 理论上只由本进程写入，但它是磁盘上的普通文件：越界的 staging 一律不认。
	if err = ensureWithin(s.updateRoot, pending.Staging); err != nil {
		writeErr(w, 409, "update_not_prepared", "更新包位置异常，请重新准备")
		return
	}
	backup := filepath.Join(filepath.Dir(s.cfg.DBPath), "backup", "pre-"+pending.Version+".db")
	if err = backupDatabase(s.st, s.cfg.DBPath, backup); err != nil {
		writeErr(w, 500, "update_backup_failed", "数据库备份失败，已中止更新")
		return
	}
	pending.Apply = true
	if err = writePending(s.pendingPath(), pending); err != nil {
		writeErr(w, 500, "update_prepare_failed", "更新状态写入失败，请检查数据目录权限")
		return
	}
	writeJSON(w, 202, map[string]any{"accepted": true, "version": pending.Version, "restarting": true})
	// 先让响应写完（前端要显示「正在重启」），再留 300ms 缓冲让启动器接手。
	time.AfterFunc(updateExitDelay, s.RequestExit)
}

// handleUpdateStatus 报告当前处于 idle / ready / applying 的哪一步，
// 并附带启动器留下的失败记录与已落地字节数——界面靠这两项解释「上次为什么没更新成」。
func (s *Server) handleUpdateStatus(w http.ResponseWriter, _ *http.Request) {
	state, version, preparedAt := "idle", "", ""
	var stagedBytes int64
	if pending, err := readPending(s.pendingPath()); err == nil {
		state, version, preparedAt = "ready", pending.Version, pending.PreparedAt
		if pending.Apply {
			state = "applying"
		}
		stagedBytes = stagedBytesOf(pending.Staging)
	}
	writeJSON(w, 200, map[string]any{
		"state":       state,
		"version":     version,
		"preparedAt":  preparedAt,
		"stagedBytes": stagedBytes,
		"lastError":   s.lastErrorReport(),
	})
}

// lastErrorReport 把 last-error.json 裁剪成界面可直接展示的对象；缺失或损坏时返回 nil（JSON null）。
func (s *Server) lastErrorReport() any {
	rec, ok := readLastError(s.lastErrorPath())
	if !ok {
		return nil
	}
	return rec
}

// readLastError 读取并裁剪 last-error.json：缺失、超限、无法解析或整份为空都按「没有失败记录」处理。
// error 文本按字符截断到 500，避免把整段启动器日志塞进状态响应。
func readLastError(path string) (updateLastError, bool) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) > updateLastErrorLimit {
		return updateLastError{}, false
	}
	var rec updateLastError
	if err = json.Unmarshal(data, &rec); err != nil {
		return updateLastError{}, false
	}
	rec.Error = clipRunes(rec.Error, updateLastErrorErrorRunes)
	if strings.TrimSpace(rec.Stage) == "" && strings.TrimSpace(rec.Reason) == "" &&
		strings.TrimSpace(rec.Error) == "" && strings.TrimSpace(rec.Time) == "" {
		return updateLastError{}, false
	}
	return rec, true
}

// clipRunes 按字符（不是字节）截断，避免把中文切成半个 UTF-8。
func clipRunes(text string, max int) string {
	if max <= 0 || utf8.RuneCountInString(text) <= max {
		return text
	}
	return string([]rune(text)[:max])
}

// stagedBytesOf 汇总 staging 里的文件字节数（不含目录），用来告诉界面「更新包已落地多少」。
// 纯统计用途：任何文件系统异常都按 0 处理，状态接口不能因此报错。
func stagedBytesOf(staging string) int64 {
	if strings.TrimSpace(staging) == "" {
		return 0
	}
	var total int64
	_ = filepath.WalkDir(staging, func(_ string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil // 尽力而为：读不到的子树直接跳过
		}
		if entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

// RequestExit 请求引擎退出：同一实例只触发一次，重复调用安全。
func (s *Server) RequestExit() {
	s.exitOnce.Do(func() {
		if s.exitCh != nil {
			close(s.exitCh)
		}
	})
}

// ExitRequested 返回在「应用更新」时被关闭的通道，供 main 与信号量一起 select。
func (s *Server) ExitRequested() <-chan struct{} { return s.exitCh }

// fetchToFile 下载一个资产到磁盘，返回小写十六进制 SHA-256 与实际字节数。
// 超过 limit 立刻失败并删除临时文件：宁可报「包太大」也不把磁盘写满。
func fetchToFile(ctx context.Context, client *http.Client, url, dst string, limit int64) (string, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, errors.New("下载地址无效")
	}
	req.Header.Set("Accept", "application/octet-stream")
	req.Header.Set("User-Agent", "TermDeck/"+Version)
	res, err := client.Do(req)
	if err != nil {
		return "", 0, errors.New("无法连接发布源")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("发布源返回 HTTP %d", res.StatusCode)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", 0, errors.New("无法写入更新目录")
	}
	digest := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, digest), io.LimitReader(res.Body, limit+1))
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(dst)
		return "", 0, errors.New("下载中断")
	}
	if n > limit {
		_ = os.Remove(dst)
		return "", 0, fmt.Errorf("更新包超过 %d MiB 上限", limit>>20)
	}
	return hex.EncodeToString(digest.Sum(nil)), n, nil
}

// fetchBytes 把一个小文件整体读进内存（SHA256SUMS 这类校验清单）。
func fetchBytes(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.New("下载地址无效")
	}
	req.Header.Set("User-Agent", "TermDeck/"+Version)
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接发布源")
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("发布源返回 HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, errors.New("读取失败")
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("文件超过 %d KiB 上限", limit>>10)
	}
	return data, nil
}

// extractPackage 把 zip 安全解压到 staging：先重建空目录，任何条目不合规就整体失败。
func extractPackage(zipPath, staging string) error {
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return err
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("%w: 无法读取压缩包", errUnsafePackage)
	}
	defer func() { _ = zr.Close() }()
	if len(zr.File) > updateMaxEntries {
		return fmt.Errorf("%w: 条目数超过 %d", errUnsafePackage, updateMaxEntries)
	}
	// 声明大小只是第一条闸：真正的上限按「实际写出的字节」再算一次，防头部撒谎的压缩炸弹。
	var declaredTotal, writtenTotal int64
	for _, entry := range zr.File {
		rel, err := safeArchivePath(entry.Name)
		if err != nil {
			return err
		}
		if mode := entry.Mode(); mode&(os.ModeSymlink|os.ModeDevice|os.ModeCharDevice|os.ModeNamedPipe|os.ModeSocket|os.ModeIrregular) != 0 {
			return fmt.Errorf("%w: 条目 %q 不是普通文件", errUnsafePackage, entry.Name)
		}
		dest := filepath.Join(staging, rel)
		if err = ensureWithin(staging, dest); err != nil {
			return err
		}
		if entry.FileInfo().IsDir() {
			if err = os.MkdirAll(dest, 0o700); err != nil {
				return err
			}
			continue
		}
		if entry.UncompressedSize64 > updateMaxFileBytes {
			return fmt.Errorf("%w: 条目 %q 超过单文件上限", errUnsafePackage, entry.Name)
		}
		declaredTotal += int64(entry.UncompressedSize64)
		if declaredTotal > updateMaxTotalBytes {
			return fmt.Errorf("%w: 解压总量超过上限", errUnsafePackage)
		}
		if err = os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		written, err := writeZipEntry(entry, dest)
		if err != nil {
			return err
		}
		writtenTotal += written
		if writtenTotal > updateMaxTotalBytes {
			return fmt.Errorf("%w: 解压总量超过上限", errUnsafePackage)
		}
	}
	return nil
}

// safeArchivePath 校验条目名并返回相对路径；符号链接/目录穿越/盘符一律拒绝。
func safeArchivePath(name string) (string, error) {
	if name == "" || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("%w: 条目名为空或含 NUL", errUnsafePackage)
	}
	if strings.HasPrefix(name, "/") || strings.HasPrefix(name, "\\") {
		return "", fmt.Errorf("%w: 条目 %q 使用了绝对路径", errUnsafePackage, name)
	}
	if filepath.VolumeName(name) != "" || (len(name) >= 2 && name[1] == ':') {
		return "", fmt.Errorf("%w: 条目 %q 带盘符", errUnsafePackage, name)
	}
	// 反斜杠在 zip 里不合法，但恶意包会用 `..\` 绕过只按 '/' 切分的检查，所以两种分隔符都切。
	segments := strings.Split(strings.ReplaceAll(name, "\\", "/"), "/")
	for _, segment := range segments {
		if segment == ".." {
			return "", fmt.Errorf("%w: 条目 %q 含 .. 段", errUnsafePackage, name)
		}
	}
	rel := filepath.Clean(filepath.FromSlash(strings.Join(segments, "/")))
	if rel == "." || rel == ".." || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", fmt.Errorf("%w: 条目 %q 落点非法", errUnsafePackage, name)
	}
	return rel, nil
}

// ensureWithin 复核 dest 确实在 root 内：Clean+Rel 之后不允许出现 `..` 或绝对路径。
func ensureWithin(root, dest string) error {
	rel, err := filepath.Rel(root, dest)
	if err != nil {
		return fmt.Errorf("%w: 无法确定条目落点", errUnsafePackage)
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: 条目落点越出 staging", errUnsafePackage)
	}
	return nil
}

// writeZipEntry 把单个条目写成一个普通文件，返回实际写出的字节数；
// 单文件与总量都按真实字节复核（头部声明可以撒谎）。
func writeZipEntry(entry *zip.File, dest string) (int64, error) {
	rc, err := entry.Open()
	if err != nil {
		return 0, fmt.Errorf("%w: 无法读取条目 %q", errUnsafePackage, entry.Name)
	}
	defer func() { _ = rc.Close() }()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	written, copyErr := io.Copy(out, io.LimitReader(rc, updateMaxFileBytes+1))
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		return 0, errors.New("写入解压文件失败")
	}
	if written > updateMaxFileBytes {
		return 0, fmt.Errorf("%w: 条目 %q 实际解压超出单文件上限", errUnsafePackage, entry.Name)
	}
	return written, nil
}

// readUpdateManifest 读取并解析 staging\version.json。
func readUpdateManifest(staging string) (updateManifest, error) {
	data, err := os.ReadFile(filepath.Join(staging, updateManifestName))
	if err != nil {
		return updateManifest{}, err
	}
	if len(data) > updateManifestLimit {
		return updateManifest{}, errInvalidManifest
	}
	var manifest updateManifest
	if err = json.Unmarshal(data, &manifest); err != nil {
		return updateManifest{}, err
	}
	return manifest, nil
}

// stagedEntry 把清单里的相对路径解析到 staging 内，并确认它存在且类型正确。
func stagedEntry(staging, rel string, wantDir bool) (string, bool) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", false
	}
	safe, err := safeArchivePath(trimmed)
	if err != nil {
		return "", false
	}
	full := filepath.Join(staging, safe)
	if ensureWithin(staging, full) != nil {
		return "", false
	}
	info, err := os.Stat(full)
	if err != nil {
		return "", false
	}
	if wantDir != info.IsDir() {
		return "", false
	}
	return full, true
}

// pickUpdateAssets 在发布资产里挑出完整包与校验文件；名称缺失即视为发布不完整。
func pickUpdateAssets(assets []releaseAsset) (*releaseAsset, *releaseAsset) {
	var zipAsset, sumsAsset *releaseAsset
	for i := range assets {
		name := strings.TrimSpace(assets[i].Name)
		switch {
		case zipAsset == nil && strings.Contains(name, updatePackageSuffix):
			zipAsset = &assets[i]
		case sumsAsset == nil && name == updateChecksumsName:
			sumsAsset = &assets[i]
		}
	}
	return zipAsset, sumsAsset
}

// checksumFor 在 SHA256SUMS 里查一个文件名的摘要，容忍前导 '*' 与大小写差异。
func checksumFor(sums []byte, name string) (string, bool) {
	want := strings.ToLower(filepath.Base(filepath.FromSlash(name)))
	for _, line := range strings.Split(string(sums), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexAny(line, " \t")
		if i <= 0 {
			continue
		}
		digest := strings.TrimSpace(line[:i])
		listed := strings.TrimSpace(line[i:])
		listed = strings.TrimPrefix(listed, "*")
		if !isHexSHA256(digest) {
			continue
		}
		if strings.ToLower(filepath.Base(filepath.FromSlash(listed))) == want {
			return digest, true
		}
	}
	return "", false
}

// isHexSHA256 报告字符串是否是 64 位十六进制摘要。
func isHexSHA256(text string) bool {
	if len(text) != 64 {
		return false
	}
	_, err := hex.DecodeString(text)
	return err == nil
}

// normalizeReleaseVersion 去掉标签前缀 v/V，得到产品版本号。
func normalizeReleaseVersion(tag string) string {
	text := strings.TrimSpace(tag)
	return strings.TrimPrefix(strings.TrimPrefix(text, "v"), "V")
}

// isVersionDirName 只允许把「干净的版本号」当目录名，防止标签里带路径分隔符。
func isVersionDirName(v string) bool {
	if v == "" || v == "." || v == ".." {
		return false
	}
	if strings.ContainsAny(v, `\/:`) || strings.ContainsRune(v, 0) {
		return false
	}
	return true
}

// readPending 读取 pending.json；缺失、损坏或字段不全都按「未准备」处理。
func readPending(path string) (pendingUpdate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return pendingUpdate{}, err
	}
	var pending pendingUpdate
	if err = json.Unmarshal(data, &pending); err != nil {
		return pendingUpdate{}, err
	}
	if strings.TrimSpace(pending.Version) == "" || strings.TrimSpace(pending.Staging) == "" {
		return pendingUpdate{}, errors.New("pending update is incomplete")
	}
	// 版本号会拼进备份文件名，绝不允许带分隔符或 .. 段。
	if !isVersionDirName(pending.Version) {
		return pendingUpdate{}, errors.New("pending update version is invalid")
	}
	return pending, nil
}

// writePending 用 `.tmp` + rename 原子写入状态文件：启动器永远读不到半截 JSON。
func writePending(path string, pending pendingUpdate) error {
	data, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err = f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// pendingUsable 确认 staging 与必需组件还在：缺一个就不该让启动器开始换文件。
func pendingUsable(pending pendingUpdate) bool {
	info, err := os.Stat(pending.Staging)
	if err != nil || !info.IsDir() {
		return false
	}
	launcher, okLauncher := stagedEntry(pending.Staging, pending.Components.Launcher, false)
	core, okCore := stagedEntry(pending.Staging, pending.Components.Core, false)
	ui, okUI := stagedEntry(pending.Staging, pending.Components.UI, true)
	return okLauncher && okCore && okUI && fileExists(launcher) && fileExists(core) && fileExists(filepath.Join(ui, "index.html"))
}

// backupDatabase 在应用更新前生成数据库的完整可用快照。
//
// 不能只复制主库文件：store 启用了 WAL，装机后的第一次升级里 schema 与用户数据往往还只在
// `-wal` 里，直接 io.Copy 会得到 0 张表的 4096 字节空库，回滚时按文档恢复它等于丢库。
// 这里用 `VACUUM INTO` 从活连接（含 WAL 内容）直接写出一致性快照：
//   - 是单条 SQL 的原子快照，不需要先 checkpoint，也不会被并发读事务卡住；
//   - 不依赖 `-wal`/`-shm` 三件套的复制顺序，备份文件自身就是完整数据库；
//   - 写完立刻只读打开自检：表数量必须与源库一致且包含 users/sessions，否则中止更新。
//
// `:memory:` 或空路径（测试/独立运行的临时库）没有文件可备份，直接跳过。
func backupDatabase(st *store.Store, src, dst string) error {
	if src == "" || src == ":memory:" {
		return nil
	}
	if st == nil || st.DB() == nil {
		return errors.New("database connection is unavailable")
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("database path is not a regular file")
	}
	if err = os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	// 目标可能来自上一次失败的应用：连它的 WAL/journal 旁文件一起清掉，
	// 否则重开备份库时残留页会被当成最新内容重放。
	removeBackupFiles(dst)
	if _, err = st.DB().Exec(`VACUUM INTO ?`, dst); err != nil {
		removeBackupFiles(dst)
		return fmt.Errorf("无法生成数据库快照：%w", err)
	}
	// 快照里有用户数据与保险库密文：沿用原来的 0600 权限，别因为换了生成方式就放宽。
	if err = os.Chmod(dst, 0o600); err != nil {
		removeBackupFiles(dst)
		return fmt.Errorf("无法收紧备份文件权限：%w", err)
	}
	if err = verifyDatabaseBackup(st.DB(), dst); err != nil {
		removeBackupFiles(dst)
		return err
	}
	return nil
}

// verifyDatabaseBackup 只读打开备份库，核对它确实是一份能用的快照：
// 表数量与源库一致（且非 0），并且一定含有 users/sessions 两张核心表。
func verifyDatabaseBackup(srcDB *sql.DB, backupPath string) error {
	wantTables, err := countTables(srcDB)
	if err != nil {
		return fmt.Errorf("无法读取源库表结构：%w", err)
	}
	if wantTables == 0 {
		return errors.New("源库没有任何表，拒绝生成空备份")
	}
	backup, err := openDatabaseReadOnly(backupPath)
	if err != nil {
		return fmt.Errorf("备份库无法打开：%w", err)
	}
	defer func() { _ = backup.Close() }()
	gotTables, err := countTables(backup)
	if err != nil {
		return fmt.Errorf("备份库表结构无法读取：%w", err)
	}
	if gotTables != wantTables {
		return fmt.Errorf("备份库表数量 %d 与源库 %d 不一致", gotTables, wantTables)
	}
	for _, table := range []string{"users", "sessions"} {
		ok, err := hasTable(backup, table)
		if err != nil {
			return fmt.Errorf("备份库表结构无法读取：%w", err)
		}
		if !ok {
			return fmt.Errorf("备份库缺少 %s 表", table)
		}
	}
	return nil
}

// countTables 统计 sqlite_master 里的表数量（含 sqlite_sequence 这类内部表，源库与备份同等计入）。
func countTables(db *sql.DB) (int, error) {
	var n int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table'`).Scan(&n)
	return n, err
}

// hasTable 报告库里是否存在指定名字的表。
func hasTable(db *sql.DB, name string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	return n > 0, err
}

// openDatabaseReadOnly 以只读方式打开一个数据库文件：自检绝不能因为“打开”而改动备份。
func openDatabaseReadOnly(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path+"?mode=ro")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// removeBackupFiles 删除快照文件及其可能的 WAL/journal 旁文件，忽略不存在。
func removeBackupFiles(path string) {
	for _, stale := range []string{path, path + "-wal", path + "-shm", path + "-journal"} {
		// 不存在或删不掉都交给后续 VACUUM/自检报错，这里只负责尽力清干净。
		_ = os.Remove(stale)
	}
}
