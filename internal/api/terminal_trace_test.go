// 终端输入痕迹与并发输入拒绝的集成用例：用假通道替身观察 PTY 实际收到的字节。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 假通道只记录字节、不模拟 shell；审计走真实 SQLite 与异步写队列。
package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"termdeck/internal/terminal"
)

type fakePTY struct {
	mu      sync.Mutex
	written []byte
	out     io.Writer
	closed  chan struct{}
	once    sync.Once
}

func (p *fakePTY) Write(b []byte) (int, error) {
	p.mu.Lock()
	p.written = append(p.written, b...)
	p.mu.Unlock()
	return len(b), nil
}

func (p *fakePTY) Resize(int, int) error { return nil }

func (p *fakePTY) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

func (p *fakePTY) Wait() error { <-p.closed; return nil }

func (p *fakePTY) received() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.written)
}

// emit 让测试扮演远端进程往输出流写字节（只用于口令提示识别）。
func (p *fakePTY) emit(text string) { _, _ = p.out.Write([]byte(text)) }

type fakePTYs struct {
	mu    sync.Mutex
	items []*fakePTY
}

func (f *fakePTYs) factory() terminal.Factory {
	return func(_ context.Context, _ string, _, _ int, out io.Writer) (terminal.Channel, error) {
		p := &fakePTY{out: out, closed: make(chan struct{})}
		f.mu.Lock()
		f.items = append(f.items, p)
		f.mu.Unlock()
		return p, nil
	}
}

func (f *fakePTYs) all() []*fakePTY {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]*fakePTY(nil), f.items...)
}

func (f *fakePTYs) last() *fakePTY {
	items := f.all()
	if len(items) == 0 {
		return nil
	}
	return items[len(items)-1]
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func waitTerminalAudit(t *testing.T, s *Server, sessionID string, predicate func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		var raw string
		err := s.st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE action=? AND target=? ORDER BY id DESC LIMIT 1`, TerminalInputAction, sessionID).Scan(&raw)
		if err == nil {
			last = raw
			var detail map[string]any
			if json.Unmarshal([]byte(raw), &detail) == nil && predicate(detail) {
				return detail
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("未等到 terminal.input 审计：last=%q", last)
	return nil
}

func countTerminalAudit(t *testing.T, s *Server, sessionID string) int {
	t.Helper()
	var count int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target=?`, TerminalInputAction, sessionID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestTerminalInputAuditMaskedAndTruncated(t *testing.T) {
	s, ts, _, _, admin, _ := apiFixture(t)
	ptys := &fakePTYs{}
	s.termFactory = ptys.factory()
	conn := wsDial(t, ts, admin)
	wsSend(t, conn, terminal.TypeOpen, "sess-audit", "audit-1", map[string]int{"cols": 80, "rows": 24})
	wsState(t, conn, "audit-1", "connected")
	wsSend(t, conn, terminal.TypeData, "", "audit-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("export API_TOKEN=plain-value\r"))})

	detail := waitTerminalAudit(t, s, "sess-audit", func(m map[string]any) bool {
		return m["command"] == "export API_TOKEN=***"
	})
	if detail["source"] != "browser" || detail["truncated"] != false {
		t.Fatalf("审计明细字段异常：%#v", detail)
	}
	if got := countTerminalAudit(t, s, "sess-audit"); got != 1 {
		t.Fatalf("逐字符输入不应逐条审计，实际 %d 条", got)
	}
	if strings.Contains(ptys.last().received(), "***") {
		t.Fatal("打码不应写回 PTY")
	}

	long := strings.Repeat("x", 5000)
	wsSend(t, conn, terminal.TypeData, "", "audit-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte(long + "\r"))})
	detail = waitTerminalAudit(t, s, "sess-audit", func(m map[string]any) bool {
		truncated, _ := m["truncated"].(bool)
		return truncated
	})
	if command, _ := detail["command"].(string); len(command) != MaxAuditCommandBytes {
		t.Fatalf("超长命令应按字节截断到 %d，实际 %d", MaxAuditCommandBytes, len(command))
	}
	if len(ptys.last().received()) < 5000 {
		t.Fatal("输入应完整到达 PTY，审计截断不影响 I/O")
	}
	if got := countTerminalAudit(t, s, "sess-audit"); got != 2 {
		t.Fatalf("两条回车应各记一条审计，实际 %d 条", got)
	}

	// 输入行自身溢出时，仅保留缓冲前缀并在审计内容中显式标注。
	long = strings.Repeat("y", maxPendingLineBytes+64)
	wsSend(t, conn, terminal.TypeData, "", "audit-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte(long + "\r"))})
	detail = waitTerminalAudit(t, s, "sess-audit", func(m map[string]any) bool {
		command, _ := m["command"].(string)
		truncated, _ := m["truncated"].(bool)
		return truncated && strings.HasSuffix(command, "…[truncated]")
	})
	if command, _ := detail["command"].(string); strings.Contains(command, "y") && !strings.HasSuffix(command, "…[truncated]") {
		t.Fatal("溢出行审计必须保留前缀并显式标注截断")
	}
	if got := countTerminalAudit(t, s, "sess-audit"); got != 3 {
		t.Fatalf("溢出行应留下审计，实际 %d 条", got)
	}
}

func TestTerminalInputBusyRejectsOtherClient(t *testing.T) {
	s, ts, _, _, admin, _ := apiFixture(t)
	ptys := &fakePTYs{}
	s.termFactory = ptys.factory()
	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s.inputGate.now = clock.now

	first := wsDial(t, ts, admin)
	wsSend(t, first, terminal.TypeOpen, "sess-busy", "a-1", map[string]int{"cols": 80, "rows": 24})
	wsState(t, first, "a-1", "connected")
	wsSend(t, first, terminal.TypeData, "", "a-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo A\r"))})
	waitTerminalAudit(t, s, "sess-busy", func(m map[string]any) bool { return m["command"] == "echo A" })

	second := wsDial(t, ts, admin)
	wsSend(t, second, terminal.TypeOpen, "sess-busy", "b-1", map[string]int{"cols": 80, "rows": 24})
	wsState(t, second, "b-1", "connected")
	wsSend(t, second, terminal.TypeData, "", "b-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo B\r"))})
	busy := wsRead(t, second, func(m terminal.Envelope) bool {
		return m.Type == TypeInputBusy && m.ChannelID == "b-1"
	})
	if !strings.Contains(string(busy.Payload), `"code":"input_busy"`) {
		t.Fatalf("并发输入应返回 input_busy：%s", busy.Payload)
	}
	all := ptys.all()
	if len(all) != 2 {
		t.Fatalf("应有两条通道，实际 %d", len(all))
	}
	if strings.Contains(all[0].received(), "echo B") || strings.Contains(all[1].received(), "echo B") {
		t.Fatal("被拒绝的输入不得写入任何 PTY")
	}
	if got := countTerminalAudit(t, s, "sess-busy"); got != 1 {
		t.Fatalf("被拒绝的输入不应留下审计，实际 %d 条", got)
	}

	// 2 秒静默仍属窗口内，继续拒绝。
	clock.advance(2 * time.Second)
	wsSend(t, second, terminal.TypeData, "", "b-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo B\r"))})
	busy = wsRead(t, second, func(m terminal.Envelope) bool {
		return m.Type == TypeInputBusy && m.ChannelID == "b-1"
	})
	if !strings.Contains(string(busy.Payload), `"code":"input_busy"`) {
		t.Fatalf("3 秒窗口内应继续拒绝：%s", busy.Payload)
	}

	// 超过 3 秒静默后另一端可正常输入。
	clock.advance(2 * time.Second)
	wsSend(t, second, terminal.TypeData, "", "b-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo B\r"))})
	waitTerminalAudit(t, s, "sess-busy", func(m map[string]any) bool { return m["command"] == "echo B" })
	if !strings.Contains(all[1].received(), "echo B") {
		t.Fatal("静默窗口过后另一客户端应能输入")
	}
}

func TestTerminalInputGateWindow(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	gate := newInputGate()
	gate.now = clock.now
	if !gate.allow("s1", "a") {
		t.Fatal("首个客户端应允许")
	}
	if !gate.allow("s1", "a") {
		t.Fatal("同一客户端连续输入应允许")
	}
	if gate.allow("s1", "b") {
		t.Fatal("另一个客户端在窗口内应被拒绝")
	}
	if !gate.allow("s2", "b") {
		t.Fatal("不同终端互不影响")
	}
	clock.advance(2999 * time.Millisecond)
	if gate.allow("s1", "b") {
		t.Fatal("2.999 秒仍应拒绝")
	}
	clock.advance(time.Millisecond)
	if !gate.allow("s1", "b") {
		t.Fatal("满 3 秒后应允许")
	}
	if gate.allow("s1", "a") {
		t.Fatal("刚输入过的客户端同样占用窗口")
	}
	if !gate.allow("", "a") || !gate.allow("s3", "") {
		t.Fatal("缺少会话或客户端标识时不应阻塞")
	}
}

func TestTerminalSecretPromptNotAudited(t *testing.T) {
	s, ts, _, _, admin, _ := apiFixture(t)
	ptys := &fakePTYs{}
	s.termFactory = ptys.factory()
	conn := wsDial(t, ts, admin)
	wsSend(t, conn, terminal.TypeOpen, "sess-secret", "s-1", map[string]int{"cols": 80, "rows": 24})
	wsState(t, conn, "s-1", "connected")
	pty := ptys.last()
	pty.emit("[sudo] password for alice: ")
	wsSend(t, conn, terminal.TypeData, "", "s-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("hunter2\r"))})
	wsSend(t, conn, terminal.TypeData, "", "s-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("ls -l\r"))})

	detail := waitTerminalAudit(t, s, "sess-secret", func(m map[string]any) bool { return m["command"] == "ls -l" })
	if detail["command"] != "ls -l" {
		t.Fatalf("普通命令应被记录：%#v", detail)
	}
	if got := countTerminalAudit(t, s, "sess-secret"); got != 1 {
		t.Fatalf("口令提示后的输入不应审计，实际 %d 条", got)
	}
	var leaked int
	if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE detail_json LIKE '%hunter2%'`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatal("口令原文不得出现在审计里")
	}
	if !strings.Contains(pty.received(), "hunter2") {
		t.Fatal("口令仍应写入 PTY，只是不记录")
	}
}

func TestTerminalSecretPromptFormats(t *testing.T) {
	positives := []struct {
		name string
		out  string
	}{
		{name: "ansi password", out: "\x1b]0;remote title\x07\x1b[1;32mPassword:\x1b[0m \x1b[K"},
		{name: "passphrase without colon", out: "Enter passphrase for key '/home/u/.ssh/id_rsa'"},
		{name: "pin", out: "PIN: "},
		{name: "otp", out: "Enter OTP: "},
		{name: "verification code", out: "Verification code: "},
		{name: "chinese password", out: "请输入密码："},
		{name: "sudo", out: "[sudo] password for alice: "},
		{name: "ssh keygen", out: "Enter passphrase (empty for no passphrase): "},
	}

	for _, tc := range positives {
		t.Run(tc.name, func(t *testing.T) {
			s, ts, _, _, admin, _ := apiFixture(t)
			ptys := &fakePTYs{}
			s.termFactory = ptys.factory()
			conn := wsDial(t, ts, admin)
			const sessionID = "sess-prompt-positive"
			wsSend(t, conn, terminal.TypeOpen, sessionID, "prompt-1", map[string]int{"cols": 80, "rows": 24})
			wsState(t, conn, "prompt-1", "connected")
			ptys.last().emit(tc.out)
			const fakeSecret = "fake-secret-value"
			wsSend(t, conn, terminal.TypeData, "", "prompt-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte(fakeSecret + "\r"))})
			wsSend(t, conn, terminal.TypeData, "", "prompt-1", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo visible-audit\r"))})
			waitTerminalAudit(t, s, sessionID, func(m map[string]any) bool { return m["command"] == "echo visible-audit" })
			if countTerminalAudit(t, s, sessionID) != 1 {
				t.Fatal("提示后的输入必须跳过审计，后续普通命令仍应记录")
			}
			var leaked int
			if err := s.st.DB().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE target=? AND detail_json LIKE ?`, sessionID, "%"+fakeSecret+"%").Scan(&leaked); err != nil {
				t.Fatal(err)
			}
			if leaked != 0 {
				t.Fatal("提示后的假口令不得出现在审计里")
			}
			if !strings.Contains(ptys.last().received(), fakeSecret) {
				t.Fatal("敏感输入仍应完整写入 PTY")
			}
		})
	}
}

func TestTerminalSecretPromptFalsePositivesAndExpiry(t *testing.T) {
	negatives := []struct {
		name string
		out  string
	}{
		{name: "error code", out: "error code: "},
		{name: "status code", out: "status code: "},
		{name: "manual option", out: "--password:"},
		{name: "ordinary command", out: "$ "},
		{name: "echo text", out: "echo password: x"},
		{name: "url", out: "https://example.test/path"},
		{name: "version", out: "version 1.2.3"},
		{name: "progress carriage return", out: "Password: 99%\r"},
	}

	for _, tc := range negatives {
		t.Run(tc.name, func(t *testing.T) {
			s, ts, _, _, admin, _ := apiFixture(t)
			ptys := &fakePTYs{}
			s.termFactory = ptys.factory()
			conn := wsDial(t, ts, admin)
			const sessionID = "sess-prompt-negative"
			wsSend(t, conn, terminal.TypeOpen, sessionID, "prompt-2", map[string]int{"cols": 80, "rows": 24})
			wsState(t, conn, "prompt-2", "connected")
			ptys.last().emit(tc.out)
			wsSend(t, conn, terminal.TypeData, "", "prompt-2", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo ordinary-audit\r"))})
			waitTerminalAudit(t, s, sessionID, func(m map[string]any) bool { return m["command"] == "echo ordinary-audit" })
			if countTerminalAudit(t, s, sessionID) != 1 {
				t.Fatal("普通输入不可被误吞为提示口令")
			}
		})
	}

	// 新的非提示输出行会使较早的口令提示失效。
	t.Run("new output expires prompt", func(t *testing.T) {
		s, ts, _, _, admin, _ := apiFixture(t)
		ptys := &fakePTYs{}
		s.termFactory = ptys.factory()
		conn := wsDial(t, ts, admin)
		const sessionID = "sess-prompt-expiry"
		wsSend(t, conn, terminal.TypeOpen, sessionID, "prompt-3", map[string]int{"cols": 80, "rows": 24})
		wsState(t, conn, "prompt-3", "connected")
		ptys.last().emit("Password:")
		ptys.last().emit("\r\ncommand complete\r\n")
		wsSend(t, conn, terminal.TypeData, "", "prompt-3", map[string]string{"data": base64.StdEncoding.EncodeToString([]byte("echo later-audit\r"))})
		waitTerminalAudit(t, s, sessionID, func(m map[string]any) bool { return m["command"] == "echo later-audit" })
		if countTerminalAudit(t, s, sessionID) != 1 {
			t.Fatal("新输出行出现后，旧提示不能继续隐藏输入")
		}
	})
}

func TestSecretPromptThroughput(t *testing.T) {
	output := bytes.Repeat([]byte{'x'}, 1<<20)
	prompts := newSecretPrompts()
	start := time.Now()
	prompts.feed("throughput", output)
	elapsed := time.Since(start)
	t.Logf("1MiB ordinary terminal output processed in %s", elapsed)
	if elapsed >= 100*time.Millisecond {
		t.Fatal("ordinary terminal output processing exceeded 100ms")
	}
	if prompts.take("throughput") {
		t.Fatal("ordinary output must not trigger secret input suppression")
	}
}

func TestSecretPromptRetainsLongLineTail(t *testing.T) {
	prompts := newSecretPrompts()
	chunk := append([]byte(strings.Repeat("中", 96)), []byte(" Password:")...)
	prompts.feed("long-line", chunk)
	if !prompts.take("long-line") {
		t.Fatal("提示位于长行尾部时仍应识别")
	}
}

func TestTerminalInputLineFeed(t *testing.T) {
	var line inputLine
	lines, aborted := line.feed([]byte("abc\x7f\r"))
	if aborted || len(lines) != 1 || string(lines[0]) != "ab" {
		t.Fatalf("退格处理异常：%q aborted=%v", lines, aborted)
	}
	lines, aborted = line.feed([]byte("\x1b[200~ls -l\x1b[201~\r"))
	if aborted || len(lines) != 1 || string(lines[0]) != "ls -l" {
		t.Fatalf("粘贴标记未剥离：%q", lines)
	}
	lines, aborted = line.feed([]byte("sudo secret\x03"))
	if !aborted || len(lines) != 0 {
		t.Fatalf("Ctrl-C 应丢弃当前行：%q aborted=%v", lines, aborted)
	}
	lines, aborted = line.feed([]byte("echo "))
	lines2, _ := line.feed([]byte("hello\r"))
	if aborted || len(lines) != 0 || len(lines2) != 1 || string(lines2[0]) != "echo hello" {
		t.Fatalf("跨包累积异常：%q %q", lines, lines2)
	}
	for _, tail := range []string{
		"Password: ", "passphrase:", "Enter passphrase for key '/home/u/.ssh/id_rsa'",
		"PIN: ", "OTP: ", "MFA? ", "2FA: ", "one-time password: ", "one time password? ",
		"verification code: ", "security code：", "access code?", "auth code:", "Enter token",
		"口令：", "密码：", "验证码：", "动态码：", "安全码：", "短信验证码：", "身份验证码：", "一次性密码：",
		"[sudo] password for bob: ", "Enter passphrase (empty for no passphrase): ",
	} {
		if !promptsForSecret([]byte(tail)) {
			t.Fatal("未识别预期的口令提示")
		}
	}
	for _, tail := range []string{
		"$ ", "PS C:\\> ", "password: abc", "Connection closed.",
		"error code: ", "status code: ", "exit code: ", "http 200 code:",
		"--password:", "mysql>", "echo password: x",
		"https://example.test/path", "version 1.2.3", "Password: 99%\r",
		"man option --password:", strings.Repeat("x", 161) + " Password:",
	} {
		if promptsForSecret([]byte(tail)) {
			t.Fatal("普通输出被误判为口令提示")
		}
	}
}
