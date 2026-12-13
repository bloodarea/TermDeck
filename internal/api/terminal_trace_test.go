// 终端输入痕迹与并发输入拒绝的集成用例：用假通道替身观察 PTY 实际收到的字节。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 假通道只记录字节、不模拟 shell；审计走真实 SQLite 与异步写队列。
package api

import (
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
	for _, tail := range []string{"Password: ", "passphrase:", "密码：", "[sudo] password for bob: "} {
		if !promptsForSecret([]byte(tail)) {
			t.Fatalf("未识别口令提示：%q", tail)
		}
	}
	for _, tail := range []string{"$ ", "PS C:\\> ", "password: abc", "Connection closed."} {
		if promptsForSecret([]byte(tail)) {
			t.Fatalf("误判为口令提示：%q", tail)
		}
	}
}
