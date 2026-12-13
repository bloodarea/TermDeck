// TermDeck 启动器：定位同目录的引擎与界面、把路径通过环境变量交给引擎、等待引擎退出并透传退出码；
// 引擎退出后若留下了 data\updates\pending.json，则由这里接手替换 core\ 与 app\、重启引擎并校验版本。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 本程序必须保持“薄”：只做路径解析、进程管理与“换文件”，任何业务逻辑都留在 core。
//  2. 引擎放在 core 子目录，它自己的便携布局检测（找同级 app/index.html）不成立，三条路径必须由这里显式注入。
//  3. 子进程共用当前控制台：标准输入输出直接接过去，Ctrl+C 才能同时作用于两者。
//  4. 替换必须“能退”：core/app 先改名成 .prev 再从 staging 复制，任一步失败都要换回来，
//     并把原因写进 updates\last-error.json——半套文件启动起来只会让用户看到白屏。
//  5. 只换 core 与 app：绝不碰 data（用户数据）和 TermDeck.exe（正在运行的自己）；
//     替换只在引擎没在跑的时候做，Windows 上进程占着 exe 时改名会失败。
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Version 是启动器与引擎之间的契约版本（不是产品版本）。
// 只有引擎依赖启动器提供的能力变化时才递增；发布包把「本包要求的最低启动器版本」
// 写进 version.json 的 minLauncherVersion，引擎据此拒绝装到过旧的启动器上。
// 发布构建可用 -ldflags "-X main.Version=<v>" 覆盖。
var Version = "0.1.0"

const (
	// defaultListen 与引擎的默认监听地址保持一致；TERMDECK_LISTEN 可覆盖。
	defaultListen = "127.0.0.1:49467"
	// verifyTimeout 是「新引擎必须在这段时间内报出目标版本」的总预算（契约固定为 20 秒）。
	verifyTimeout = 20 * time.Second
	// verifyPoll 是版本探测的间隔；探得太密只会白白占住引擎的 HTTP 端口。
	verifyPoll = 250 * time.Millisecond
	// probeTimeout 是单次 /api/version 请求的超时，必须明显小于 verifyPoll 之外的总预算。
	probeTimeout = 2 * time.Second
	// manifestName 是发布包根（也是安装根）的版本清单：升级时必须跟着 core/app 一起落地，
	// 否则安装目录里的 version.json 会永远停在旧版本，与 /api/version 自相矛盾。
	manifestName = "version.json"
)

func main() {
	root, err := executableDir()
	if err != nil {
		fail("无法确定程序所在目录：" + err.Error())
	}
	// 上次替换被强行中断（断电、任务管理器结束）时先把自己救回来，再谈布局校验。
	healInterrupted(root)

	_, app, err := resolveLayout(root)
	if err != nil {
		fail(err.Error())
	}

	// 路径由启动器统一注入；用户显式设置过的环境变量不覆盖。
	setDefault("TERMDECK_WEB", app)
	setDefault("TERMDECK_DATA_DIR", filepath.Join(root, "data"))
	setDefault("TERMDECK_LOCAL_ROOT", filepath.Join(root, "data", "local"))
	// 引擎不猜自己的外壳是谁：把启动器契约版本显式传下去，供 /api/version 与更新前校验使用。
	_ = os.Setenv("TERMDECK_LAUNCHER_VERSION", Version)

	l := &launcher{
		root:    root,
		dataDir: strings.TrimSpace(os.Getenv("TERMDECK_DATA_DIR")),
		listen:  listenAddr(),
		probe:   probeVersion,
		timing:  defaultTiming(),
	}
	// 引擎路径每次启动都重新解析：更新可能刚把 core/app 换过，闭包里不能缓存旧路径。
	l.launch = func() (engineProc, error) {
		corePath, _, rerr := resolveLayout(root)
		if rerr != nil {
			return nil, rerr
		}
		return startEngine(corePath, root)
	}

	code, err := l.run()
	if err != nil {
		fail(err.Error())
	}
	os.Exit(code)
}

// ---------------------------------------------------------------------------
// 启动器主循环
// ---------------------------------------------------------------------------

// launcher 把一次进程生命周期串起来：启动前检查待更新 → 等待引擎退出 → 退出后再检查。
type launcher struct {
	root    string
	dataDir string
	listen  string
	launch  func() (engineProc, error)
	probe   func(listen string) (string, error)
	timing  verifyTiming
}

// run 返回引擎的退出码：只有引擎正常退出且没有新的待更新时才结束，否则先应用更新再继续等待。
func (l *launcher) run() (int, error) {
	proc, err := l.beginRound()
	if err != nil {
		return 0, err
	}
	for {
		code := waitExit(proc)
		res, err := l.apply()
		if err != nil {
			return 0, err
		}
		if res.Engine == nil {
			// 没有新落下的更新：保持原有语义，把引擎的退出码原样透传出去。
			return code, nil
		}
		proc = res.Engine
	}
}

// beginRound 处理启动前的待更新；没有更新时按现状启动引擎。
func (l *launcher) beginRound() (engineProc, error) {
	res, err := l.apply()
	if err != nil {
		return nil, err
	}
	if res.Engine != nil {
		return res.Engine, nil
	}
	return l.launch()
}

func (l *launcher) apply() (applyResult, error) {
	return applyPending(l.root, l.dataDir, l.listen, l.launch, l.probe, l.timing)
}

// waitExit 等待引擎退出并取回退出码。
func waitExit(p engineProc) int {
	<-p.Done()
	return p.ExitCode()
}

// ---------------------------------------------------------------------------
// 待更新：读取、替换、校验、回滚
// ---------------------------------------------------------------------------

// pendingUpdate 是引擎准备的待应用更新（契约 v1，字段名与引擎侧冻结，不得改名）。
// DataVersion 与 MinLauncherVersion 是引擎之间的事情：启动器只负责换文件与启动，
// 是否该装到这台机器上由写 pending 的引擎判断，这里不重复解释。
type pendingUpdate struct {
	Apply              bool              `json:"apply"`
	Version            string            `json:"version"`
	DataVersion        int               `json:"dataVersion"`
	MinLauncherVersion string            `json:"minLauncherVersion"`
	PackageSha256      string            `json:"packageSha256"`
	PreparedAt         string            `json:"preparedAt"`
	Staging            string            `json:"staging"`
	Components         map[string]string `json:"components"`
}

// appliedRecord 记录最近一次成功应用的更新。
type appliedRecord struct {
	Version string `json:"version"`
	At      string `json:"at"`
	Sha256  string `json:"sha256"`
}

// lastErrorRecord 记录最近一次失败：stage 是失败阶段，reason 只在版本校验失败时给出。
type lastErrorRecord struct {
	Stage  string `json:"stage"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error"`
	Time   string `json:"time"`
}

// applyResult 是一次 pending 处理的结果。
type applyResult struct {
	// Pending 非 nil 表示本次处理过一条待更新（应用成功或已回滚）。
	Pending *pendingUpdate
	// Engine 非 nil 表示本函数已经启动了引擎，调用方只需等待它退出。
	Engine engineProc
}

// applyPending 执行「读 pending → 换文件 → 起新引擎 → 校验版本」，没有待更新时返回零值。
//
// 依赖全部由参数注入：launch 启动引擎、probe 查询 /api/version。单测里换成假实现即可，
// 不会真的拉起进程，也不会真的访问网络。
func applyPending(
	root, dataDir, listen string,
	launch func() (engineProc, error),
	probe func(listen string) (string, error),
	timing verifyTiming,
) (applyResult, error) {
	timing = timing.norm()
	pend := readPending(pendingPath(dataDir))
	if pend == nil {
		return applyResult{}, nil
	}

	staging := strings.TrimSpace(pend.Staging)
	if staging != "" && !filepath.IsAbs(staging) {
		// 契约要求绝对路径；万一写成了相对路径，按发行包根目录解释而不是当前工作目录。
		staging = filepath.Join(root, staging)
	}
	target := strings.TrimSpace(pend.Version)
	if err := validatePending(staging, target); err != nil {
		return applyResult{}, recordFatal(dataDir, lastErrorRecord{Stage: "validate", Error: err.Error()}, err)
	}

	logf("[更新] 开始应用 %s：替换 core 与 app", target)
	if err := replaceFromStaging(root, staging); err != nil {
		rec := lastErrorRecord{Stage: stageOf(err), Error: err.Error()}
		if rerr := restoreComponents(root); rerr != nil {
			rec.Stage = "rollback"
			rec.Error += "；回滚失败：" + rerr.Error()
		}
		return applyResult{}, recordFatal(dataDir, rec, err)
	}

	// 替换成功：先吃掉 pending，避免同一个包在每次启动时被反复应用。
	removeFile(pendingPath(dataDir))
	// 契约要求在重启引擎前写出 applied.json；若随后校验失败会由回滚撤回，不谎称已升级。
	if err := writeState(appliedPath(dataDir), appliedRecord{
		Version: target,
		At:      time.Now().UTC().Format(time.RFC3339),
		Sha256:  strings.TrimSpace(pend.PackageSha256),
	}); err != nil {
		logf("[更新] 写 applied.json 失败（忽略）：%v", err)
	}

	proc, err := launch()
	if err != nil {
		// 新版本根本起不来：退回旧版本，用户仍然能用上原来的界面。
		return rollbackAndRelaunch(root, dataDir, "start_failed", err.Error(), pend, launch)
	}

	out := waitVersion(proc, listen, target, probe, timing)
	if out.ok {
		removePrev(root)
		logf("[更新] %s 已生效", target)
		return applyResult{Pending: pend, Engine: proc}, nil
	}

	// 版本不符或新引擎在校验窗口内退出：先结束新进程，再把 .prev 换回来。
	// Windows 上进程还占着 core\termdeck-core.exe 时改名会失败，必须等它真的退出。
	proc.Kill()
	<-proc.Done()
	detail := out.detail
	if detail == "" {
		detail = "新引擎上报的版本与目标不一致"
	}
	return rollbackAndRelaunch(root, dataDir, out.reason, detail, pend, launch)
}

// rollbackAndRelaunch 把 core/app 退回 .prev、记录 last-error，再拉起旧版本引擎继续等待。
func rollbackAndRelaunch(
	root, dataDir, reason, detail string,
	pend *pendingUpdate,
	launch func() (engineProc, error),
) (applyResult, error) {
	rec := lastErrorRecord{Stage: "verify", Reason: reason, Error: detail}
	if err := restoreComponents(root); err != nil {
		rec.Stage = "rollback"
		rec.Error = detail + "；回滚失败：" + err.Error()
		_ = writeLastError(dataDir, rec)
		return applyResult{}, fmt.Errorf("回滚到旧版本失败：%w", err)
	}
	// 更新没有真正生效：撤掉刚写的 applied.json，免得界面谎称已升级。
	removeFile(appliedPath(dataDir))
	if err := writeLastError(dataDir, rec); err != nil {
		logf("[更新] 写 last-error.json 失败：%v", err)
	}
	logf("[更新] %s 未生效（%s），已回滚到原版本：%s", pend.Version, reason, detail)
	proc, err := launch()
	if err != nil {
		return applyResult{}, fmt.Errorf("回滚后重新启动引擎失败：%w", err)
	}
	return applyResult{Pending: pend, Engine: proc}, nil
}

// versionWaitResult 是版本校验结果：ok 为真表示新引擎已经报出目标版本。
type versionWaitResult struct {
	ok     bool
	reason string // version_mismatch | start_failed
	detail string
}

// waitVersion 在预算时间内轮询 /api/version，直到目标版本出现、引擎退出或超时。
func waitVersion(
	proc engineProc,
	listen, target string,
	probe func(listen string) (string, error),
	timing verifyTiming,
) versionWaitResult {
	deadline := timing.now().Add(timing.total)
	lastErr := ""
	for {
		select {
		case <-proc.Done():
			return versionWaitResult{
				reason: "start_failed",
				detail: fmt.Sprintf("新引擎在校验窗口内退出（退出码 %d）", proc.ExitCode()),
			}
		default:
		}
		switch got, err := probe(listen); {
		case err != nil:
			lastErr = err.Error()
		case got == target:
			return versionWaitResult{ok: true}
		default:
			// 版本是编译进二进制的常量：一旦报出别的版本，它就不可能再变成目标版本。
			// 这里立刻判失败，不必空等满 20 秒，也避免把「版本不符」误记成「启动失败」。
			return versionWaitResult{
				reason: "version_mismatch",
				detail: fmt.Sprintf("新引擎上报版本 %q，目标 %q", got, target),
			}
		}
		if !timing.now().Before(deadline) {
			detail := "新引擎在 " + timing.total.String() + " 内没有响应 /api/version"
			if lastErr != "" {
				detail += "：" + lastErr
			}
			return versionWaitResult{reason: "start_failed", detail: detail}
		}
		timing.sleep(timing.every)
	}
}

// verifyTiming 是版本校验的时间轴与时钟；测试里可以压到毫秒级，不必真等 20 秒。
type verifyTiming struct {
	total time.Duration
	every time.Duration
	now   func() time.Time
	sleep func(time.Duration)
}

func defaultTiming() verifyTiming {
	return verifyTiming{total: verifyTimeout, every: verifyPoll, now: time.Now, sleep: time.Sleep}
}

// norm 补齐零值，避免调用方漏填时退化成忙等或永不过期。
func (t verifyTiming) norm() verifyTiming {
	if t.total <= 0 {
		t.total = verifyTimeout
	}
	if t.every <= 0 {
		t.every = verifyPoll
	}
	if t.now == nil {
		t.now = time.Now
	}
	if t.sleep == nil {
		t.sleep = time.Sleep
	}
	return t
}

// ---------------------------------------------------------------------------
// 文件替换
// ---------------------------------------------------------------------------

// validatePending 在动任何文件之前校验包结构与目标版本：缺东西就整体放弃，绝不半途替换。
func validatePending(staging, target string) error {
	if strings.TrimSpace(target) == "" {
		return errors.New("pending.json 没有写目标版本 version")
	}
	if staging == "" {
		return errors.New("pending.json 没有写 staging 解压目录")
	}
	if !isDir(staging) {
		return fmt.Errorf("staging 目录不存在：%s", staging)
	}
	coreSrc := filepath.Join(staging, "core")
	if !isDir(coreSrc) {
		return fmt.Errorf("staging 里缺少 core 目录：%s", coreSrc)
	}
	if !isFile(filepath.Join(coreSrc, coreName())) {
		return fmt.Errorf("staging 里缺少引擎 core\\%s", coreName())
	}
	appSrc := filepath.Join(staging, "app")
	if !isDir(appSrc) {
		return fmt.Errorf("staging 里缺少 app 目录：%s", appSrc)
	}
	if !isFile(filepath.Join(appSrc, "index.html")) {
		return fmt.Errorf("staging 的 app 里缺少 index.html：%s", appSrc)
	}
	return nil
}

// stageError 把失败阶段带进错误信息，便于写 last-error.json 时区分备份/复制/清理。
type stageError struct {
	stage string
	err   error
}

func (e stageError) Error() string { return e.err.Error() }
func (e stageError) Unwrap() error { return e.err }

func stageOf(err error) string {
	var se stageError
	if errors.As(err, &se) {
		return se.stage
	}
	return "unknown"
}

// replaceFromStaging 把 staging 的 core、app 以及根 version.json 换进发行包根目录。
//
// 顺序固定：先清 .prev 残留 → 再把现有目录（与根 version.json）改名成 .prev →
// 最后从 staging 复制新目录并原子安装 version.json。
// 任一步失败都返回带阶段的错误，由调用方统一回滚（version.json 也一起退回）。
func replaceFromStaging(root, staging string) error {
	names := []string{"core", "app"}
	manifest := filepath.Join(root, manifestName)
	manifestPrev := manifest + ".prev"
	manifestSrc := filepath.Join(staging, manifestName)
	// 1) 清掉上一次留下的备份，否则 rename 会因为目标已存在而失败。
	for _, name := range names {
		prev := filepath.Join(root, name+".prev")
		if err := os.RemoveAll(prev); err != nil {
			return stageError{stage: "cleanup", err: fmt.Errorf("删除残留 %s 失败：%w", prev, err)}
		}
	}
	if err := os.RemoveAll(manifestPrev); err != nil {
		return stageError{stage: "cleanup", err: fmt.Errorf("删除残留 %s 失败：%w", manifestPrev, err)}
	}
	// 2) 现有目录改名备份；目录不存在（缺件安装）时没有可备份的东西，跳过。
	for _, name := range names {
		live := filepath.Join(root, name)
		if !isDir(live) {
			continue
		}
		if err := os.Rename(live, live+".prev"); err != nil {
			return stageError{stage: "backup", err: fmt.Errorf("备份 %s 失败：%w", live, err)}
		}
	}
	// 2b) 旧 version.json 也要留底：版本校验失败回滚时不能留下“新版本号 + 旧程序”。
	if isFile(manifestSrc) && isFile(manifest) {
		if err := os.Rename(manifest, manifestPrev); err != nil {
			return stageError{stage: "backup", err: fmt.Errorf("备份 %s 失败：%w", manifest, err)}
		}
	}
	// 3) 复制新目录：发布包是纯文件树，复制完再校验留给引擎自己。
	for _, name := range names {
		if err := copyTree(filepath.Join(staging, name), filepath.Join(root, name)); err != nil {
			return stageError{stage: "copy", err: fmt.Errorf("安装 %s 失败：%w", name, err)}
		}
	}
	// 4) 根 version.json 与 core/app 同批次更新：升级成功后安装根必须报出新版本。
	//    包根没有 version.json 时保持现状（不删除旧文件），兼容手工拼的安装目录。
	if isFile(manifestSrc) {
		if err := installManifest(manifestSrc, manifest); err != nil {
			return stageError{stage: "copy", err: fmt.Errorf("安装 %s 失败：%w", manifestName, err)}
		}
	}
	return nil
}

// installManifest 把 staging 根的 version.json 原子复制到安装根：
// 先写同目录临时文件再改名，中途失败不会把旧的 version.json 截断成半个 JSON。
func installManifest(src, dst string) error {
	tmp := dst + ".tmp"
	if err := copyFile(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// restoreComponents 尽力把 core/app 与根 version.json 的 .prev 换回来：
// 新目录（可能是半成品）先删掉再改名。
// 返回第一个错误，但不会因为一个组件失败就跳过另一个。
func restoreComponents(root string) error {
	var firstErr error
	for _, name := range []string{"core", "app"} {
		live := filepath.Join(root, name)
		prev := live + ".prev"
		if !isDir(prev) {
			continue
		}
		if err := os.RemoveAll(live); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("回滚 %s 失败：%w", name, err)
			}
			continue
		}
		if err := os.Rename(prev, live); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("回滚 %s 失败：%w", name, err)
			}
		}
	}
	// version.json 与 core/app 同一批次替换：回滚时也要退回旧版本号。
	manifest := filepath.Join(root, manifestName)
	manifestPrev := manifest + ".prev"
	if isFile(manifestPrev) {
		if err := os.RemoveAll(manifest); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("回滚 %s 失败：%w", manifestName, err)
			}
		} else if err := os.Rename(manifestPrev, manifest); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("回滚 %s 失败：%w", manifestName, err)
		}
	}
	_ = os.Remove(manifest + ".tmp")
	return firstErr
}

// healInterrupted 处理上次被强行中断的替换：新目录没复制完就断电时，core/app 会缺失而 .prev 还在。
// 只有新目录确实不存在时才动 .prev，正常启动路径完全不受影响。
func healInterrupted(root string) {
	for _, name := range []string{"core", "app"} {
		live := filepath.Join(root, name)
		prev := live + ".prev"
		if isDir(live) || !isDir(prev) {
			continue
		}
		if err := os.Rename(prev, live); err != nil {
			logf("[更新] 恢复上次中断的 %s 失败：%v", name, err)
			continue
		}
		logf("[更新] 已恢复上次中断替换的 %s（.prev 换回）", name)
	}
	// version.json 同样是“先改名再写新文件”，中断后可能只剩 .prev。
	manifest := filepath.Join(root, manifestName)
	manifestPrev := manifest + ".prev"
	if !isFile(manifest) && isFile(manifestPrev) {
		if err := os.Rename(manifestPrev, manifest); err != nil {
			logf("[更新] 恢复上次中断的 %s 失败：%v", manifestName, err)
		} else {
			logf("[更新] 已恢复上次中断替换的 %s（.prev 换回）", manifestName)
		}
	}
}

// removePrev 删除校验通过后已无用的备份目录；失败只记日志，不影响启动。
func removePrev(root string) {
	for _, name := range []string{"core", "app"} {
		if err := os.RemoveAll(filepath.Join(root, name+".prev")); err != nil {
			logf("[更新] 清理 %s.prev 失败（忽略）：%v", name, err)
		}
	}
	if err := os.Remove(filepath.Join(root, manifestName+".prev")); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logf("[更新] 清理 %s.prev 失败（忽略）：%v", manifestName, err)
	}
}

// copyTree 递归复制目录，保留权限位；发布包是纯文件树，遇到符号链接直接报错。
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			info, ierr := d.Info()
			if ierr != nil {
				return ierr
			}
			return os.MkdirAll(target, info.Mode().Perm())
		case d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("包内不允许符号链接：%s", rel)
		default:
			return copyFile(path, target)
		}
	})
}

func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// ---------------------------------------------------------------------------
// 状态文件
// ---------------------------------------------------------------------------

func updatesDir(dataDir string) string {
	return filepath.Join(dataDir, "updates")
}

func pendingPath(dataDir string) string {
	return filepath.Join(updatesDir(dataDir), "pending.json")
}

func appliedPath(dataDir string) string {
	return filepath.Join(updatesDir(dataDir), "applied.json")
}

func lastErrorPath(dataDir string) string {
	return filepath.Join(updatesDir(dataDir), "last-error.json")
}

// readPending 读取待更新描述；文件不存在、apply 不为 true 或内容损坏时返回 nil（维持现状）。
func readPending(path string) *pendingUpdate {
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logf("[更新] 读取 pending.json 失败，本次不更新：%v", err)
		}
		return nil
	}
	var p pendingUpdate
	if err := json.Unmarshal(raw, &p); err != nil {
		// 引擎可能刚好写到一半就被结束；宁可这次不更新，也不拿半截字段去换文件。
		logf("[更新] pending.json 内容无法解析，本次不更新：%v", err)
		return nil
	}
	if !p.Apply {
		return nil
	}
	return &p
}

// writeState 把 JSON 状态写到 updates 目录：先写临时文件再改名，避免引擎读到半个文件。
func writeState(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeLastError(dataDir string, rec lastErrorRecord) error {
	if rec.Time == "" {
		rec.Time = time.Now().UTC().Format(time.RFC3339)
	}
	return writeState(lastErrorPath(dataDir), rec)
}

// recordFatal 写 last-error.json 并把原始错误交给调用方：启动器随后必须以非零码退出。
func recordFatal(dataDir string, rec lastErrorRecord, err error) error {
	if rerr := writeLastError(dataDir, rec); rerr != nil {
		logf("[更新] 写 last-error.json 失败：%v", rerr)
	}
	return err
}

// removeFile 删除文件，目标不存在时静默成功。
func removeFile(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logf("[更新] 删除 %s 失败（忽略）：%v", filepath.Base(path), err)
	}
}

// ---------------------------------------------------------------------------
// 进程与探测
// ---------------------------------------------------------------------------

// engineProc 是一次引擎子进程的最小抽象：测试用假进程替代，单测里不真起进程。
type engineProc interface {
	// Done 在进程退出后关闭。
	Done() <-chan struct{}
	// ExitCode 取回退出码；Done 未关闭时会等待。
	ExitCode() int
	// Kill 尽力结束进程，已退出时是无操作。
	Kill()
}

// execEngine 是 engineProc 的真实实现。
type execEngine struct {
	cmd  *exec.Cmd
	done chan struct{}
	code int
}

func startEngine(corePath, root string) (engineProc, error) {
	cmd := exec.Command(corePath)
	cmd.Dir = root
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 core 失败：%w", err)
	}
	e := &execEngine{cmd: cmd, done: make(chan struct{})}
	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				code = 1
				logf("[错误] 等待 core 退出失败：%v", err)
			}
		}
		e.code = code
		close(e.done)
	}()
	return e, nil
}

func (e *execEngine) Done() <-chan struct{} { return e.done }

func (e *execEngine) ExitCode() int {
	<-e.done
	return e.code
}

func (e *execEngine) Kill() {
	if e.cmd.Process == nil {
		return
	}
	select {
	case <-e.done:
	default:
		_ = e.cmd.Process.Kill()
	}
}

// listenAddr 返回引擎的监听地址：与引擎自身读取 TERMDECK_LISTEN 的规则保持一致。
func listenAddr() string {
	if v := strings.TrimSpace(os.Getenv("TERMDECK_LISTEN")); v != "" {
		return v
	}
	return defaultListen
}

// probeVersion 查询引擎的 /api/version，返回它上报的产品版本。
func probeVersion(listen string) (string, error) {
	client := &http.Client{Timeout: probeTimeout}
	res, err := client.Get("http://" + hostForProbe(listen) + "/api/version")
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("/api/version 返回 HTTP %d", res.StatusCode)
	}
	var body struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&body); err != nil {
		return "", fmt.Errorf("/api/version 内容无法解析：%w", err)
	}
	return strings.TrimSpace(body.Version), nil
}

// hostForProbe 把监听地址换成本机可连的地址：引擎可能监听 0.0.0.0、:: 或只写端口。
func hostForProbe(listen string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return listen
	}
	switch host {
	case "", "0.0.0.0", "::", "[::]":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// ---------------------------------------------------------------------------
// 布局与环境
// ---------------------------------------------------------------------------

// resolveLayout 校验发行包目录结构，返回引擎与界面路径。
//
// 雷点：两个路径都必须存在，缺一个就停住——半套文件启动起来只会让用户看到白屏。
func resolveLayout(root string) (corePath, appPath string, err error) {
	corePath = filepath.Join(root, "core", coreName())
	if !isFile(corePath) {
		return "", "", errors.New("找不到 core\\" + coreName() + "。\n" +
			"请确认解压完整：core 文件夹必须和 TermDeck.exe 在同一个目录，不能只拷 exe。")
	}
	appPath = filepath.Join(root, "app")
	if !isFile(filepath.Join(appPath, "index.html")) {
		return "", "", errors.New("找不到 app\\index.html。\n" +
			"app 是界面文件，必须和 TermDeck.exe 在同一个目录，不能改名或删除。")
	}
	return corePath, appPath, nil
}

func coreName() string {
	if runtime.GOOS == "windows" {
		return "termdeck-core.exe"
	}
	return "termdeck-core"
}

func executableDir() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Dir(p), nil
}

func setDefault(key, value string) {
	if os.Getenv(key) == "" {
		_ = os.Setenv(key, value)
	}
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// logf 输出带缩进的进度日志：启动器与引擎共用控制台，前缀要把两边区分开。
func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "  "+format+"\n", args...)
}

// fail 打印原因并停住，避免双击启动时窗口瞬间消失看不到原因。
func fail(msg string) {
	fmt.Fprintln(os.Stderr, "  [错误] "+msg)
	if os.Getenv("TERMDECK_NO_PAUSE") == "" && stdinIsConsole() {
		fmt.Fprintln(os.Stderr, "\n按回车键关闭窗口…")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(1)
}
