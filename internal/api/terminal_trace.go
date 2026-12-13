// 终端输入痕迹：回车提交的整行落审计、单终端的并发输入拒绝、口令提示行不落库。
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// 雷点：
//  1. 只记「命令格式」：不记逐字符输入、不记输出、不记密码；值由 mask.go 统一打码。
//  2. 审计写入不得阻塞终端 I/O：入队即返回，队列满只记 debug，失败只记 warn。
//  3. input_busy 只拒绝别的客户端这次输入，不关闭通道、不回显、不写 PTY。
package api

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"termdeck/internal/auth"
	"termdeck/internal/store"
	"termdeck/internal/terminal"
)

const (
	// TerminalInputAction 是「终端提交了一条命令」的审计动作名。
	TerminalInputAction = "terminal.input"
	// inputBusyWindow：别的客户端在这个窗口内有输入，本客户端输入就被拒绝。
	inputBusyWindow = 3 * time.Second
	// inputQueueSize 是审计异步队列长度；满时丢弃并记 debug，不反压终端。
	inputQueueSize = 256
	// maxPendingLineBytes 限制单行累积内存；超出的字节直接丢弃（审计本身还会截断到 4KB）。
	maxPendingLineBytes = 64 << 10
	// promptTailBytes 是识别口令提示需要保留的输出尾部长度。
	promptTailBytes = 256
)

var secretPromptRe = regexp.MustCompile(`(?i)(password|passphrase|passcode|口令|密码)`)

// inputGate 记录「每个终端会话最近一次输入来自哪个 WS 客户端」。
type inputGate struct {
	mu     sync.Mutex
	owners map[string]inputOwner
	window time.Duration
	now    func() time.Time
}

type inputOwner struct {
	client string
	at     time.Time
}

func newInputGate() *inputGate {
	return &inputGate{owners: map[string]inputOwner{}, window: inputBusyWindow, now: time.Now}
}

// allow 判断本次输入是否可写入 PTY；同一客户端连续输入始终允许。
func (g *inputGate) allow(sessionID, clientID string) bool {
	if sessionID == "" || clientID == "" {
		return true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if owner, ok := g.owners[sessionID]; ok && owner.client != clientID && now.Sub(owner.at) < g.window {
		return false
	}
	g.owners[sessionID] = inputOwner{client: clientID, at: now}
	if len(g.owners) > 4096 {
		cutoff := now.Add(-g.window)
		for id, owner := range g.owners {
			if owner.at.Before(cutoff) {
				delete(g.owners, id)
			}
		}
	}
	return true
}

// inputLine 把终端输入逐字节解析成「回车提交的整行」。
type inputLine struct {
	buf []byte
	esc int // 0 普通；1 收到 ESC；2 CSI；3 OSC
}

// feed 返回本次输入里提交的整行，以及是否按下了取消键（^C/^U）。
func (l *inputLine) feed(p []byte) ([][]byte, bool) {
	var lines [][]byte
	aborted := false
	for _, c := range p {
		switch l.esc {
		case 1:
			switch c {
			case '[':
				l.esc = 2
			case ']':
				l.esc = 3
			default:
				l.esc = 0
			}
			continue
		case 2:
			if c >= 0x40 && c <= 0x7e {
				l.esc = 0
			}
			continue
		case 3:
			if c == 0x07 {
				l.esc = 0
			} else if c == 0x1b {
				l.esc = 1
			}
			continue
		}
		switch {
		case c == 0x1b:
			l.esc = 1
		case c == '\r' || c == '\n':
			if len(l.buf) > 0 {
				lines = append(lines, append([]byte(nil), l.buf...))
				l.buf = l.buf[:0]
			}
		case c == 0x7f || c == 0x08:
			l.buf = trimLastRune(l.buf)
		case c == 0x03 || c == 0x15:
			l.buf = l.buf[:0]
			aborted = true
		case c == 0x17:
			l.buf = trimLastWord(l.buf)
		case c < 0x20:
			// 其它控制键不属于命令文本（方向键等由 ESC 状态机吃掉）。
		default:
			if len(l.buf) < maxPendingLineBytes {
				l.buf = append(l.buf, c)
			}
		}
	}
	return lines, aborted
}

func trimLastRune(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	_, size := utf8.DecodeLastRune(b)
	if size <= 0 {
		size = 1
	}
	return b[:len(b)-size]
}

func trimLastWord(b []byte) []byte {
	for len(b) > 0 && b[len(b)-1] == ' ' {
		b = b[:len(b)-1]
	}
	for len(b) > 0 && b[len(b)-1] != ' ' {
		b = trimLastRune(b)
	}
	return b
}

// secretPrompts 只根据输出尾部判断「下一次提交的是口令」，不保留输出内容。
type secretPrompts struct {
	mu     sync.Mutex
	tails  map[string][]byte
	hidden map[string]bool
}

func newSecretPrompts() *secretPrompts {
	return &secretPrompts{tails: map[string][]byte{}, hidden: map[string]bool{}}
}

func (p *secretPrompts) feed(channelID string, out []byte) {
	if channelID == "" || len(out) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	tail := append(p.tails[channelID], out...)
	if len(tail) > promptTailBytes {
		tail = append([]byte(nil), tail[len(tail)-promptTailBytes:]...)
	}
	p.tails[channelID] = tail
	if promptsForSecret(tail) {
		p.hidden[channelID] = true
	}
}

// take 取出并清除「下一次提交不记录」的标记。
func (p *secretPrompts) take(channelID string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	hidden := p.hidden[channelID]
	delete(p.hidden, channelID)
	delete(p.tails, channelID)
	return hidden
}

func (p *secretPrompts) clear(channelID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.hidden, channelID)
	delete(p.tails, channelID)
}

// promptsForSecret 只看输出的最后一行是否以口令提示结尾。
func promptsForSecret(tail []byte) bool {
	line := string(tail)
	if i := strings.LastIndexAny(line, "\r\n"); i >= 0 {
		line = line[i+1:]
	}
	line = strings.TrimRight(line, " \t")
	if line == "" {
		return false
	}
	lower := strings.ToLower(line)
	// 口令提示一定以冒号结尾；同时限制关键词，避免普通命令输出被误判。
	if !strings.HasSuffix(lower, ":") && !strings.HasSuffix(lower, "：") {
		return false
	}
	return secretPromptRe.MatchString(lower)
}

// inputAuditor 用单协程串行写审计，submit 永不阻塞调用方。
type inputAuditor struct {
	mu     sync.Mutex
	closed bool
	once   sync.Once
	queue  chan store.Audit
	stop   chan struct{}
	done   chan struct{}
	st     *store.Store
	log    *slog.Logger
}

func newInputAuditor(st *store.Store, log *slog.Logger) *inputAuditor {
	if log == nil {
		log = slog.Default()
	}
	a := &inputAuditor{queue: make(chan store.Audit, inputQueueSize), stop: make(chan struct{}), done: make(chan struct{}), st: st, log: log}
	go a.run()
	return a
}

func (a *inputAuditor) submit(v store.Audit) bool {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return false
	}
	queue := a.queue
	a.mu.Unlock()
	select {
	case queue <- v:
		return true
	default:
		return false
	}
}

func (a *inputAuditor) close() {
	a.once.Do(func() {
		a.mu.Lock()
		a.closed = true
		a.mu.Unlock()
		close(a.stop)
	})
	<-a.done
}

func (a *inputAuditor) run() {
	defer close(a.done)
	for {
		select {
		case v := <-a.queue:
			a.write(v)
		case <-a.stop:
			for {
				select {
				case v := <-a.queue:
					a.write(v)
				default:
					return
				}
			}
		}
	}
}

func (a *inputAuditor) write(v store.Audit) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := a.st.Audit(ctx, v); err != nil {
		a.log.Warn("终端输入审计写入失败", "err", err)
	}
}

// terminalTrace 是一条 WS 连接上的输入痕迹状态：按通道累积行、按通道识别口令提示。
type terminalTrace struct {
	server   *Server
	actor    auth.Principal
	prompts  *secretPrompts
	lines    map[string]*inputLine
	sessions map[string]string
}

func newTerminalTrace(s *Server, actor auth.Principal) *terminalTrace {
	return &terminalTrace{server: s, actor: actor, prompts: newSecretPrompts(), lines: map[string]*inputLine{}, sessions: map[string]string{}}
}

func (t *terminalTrace) openChannel(channelID, sessionID string) {
	if channelID == "" {
		return
	}
	t.sessions[channelID] = sessionID
	if t.lines[channelID] == nil {
		t.lines[channelID] = &inputLine{}
	}
}

// sessionOf 优先使用信封里的会话 id，退回到 open 时记住的映射。
func (t *terminalTrace) sessionOf(channelID, declared string) string {
	if declared != "" {
		return declared
	}
	return t.sessions[channelID]
}

func (t *terminalTrace) closeChannel(channelID string) {
	delete(t.lines, channelID)
	t.prompts.clear(channelID)
}

// observeOutput 只用于识别口令提示，不保存、不记录终端输出。
func (t *terminalTrace) observeOutput(channelID string, out []byte) {
	t.prompts.feed(channelID, out)
}

// acceptInput 在字节成功写入 PTY 后调用：逐行提交 terminal.input 审计。
func (t *terminalTrace) acceptInput(channelID string, data []byte) {
	if len(data) == 0 {
		return
	}
	line := t.lines[channelID]
	if line == nil {
		line = &inputLine{}
		t.lines[channelID] = line
	}
	submitted, aborted := line.feed(data)
	if aborted {
		t.prompts.clear(channelID)
	}
	sessionID := t.sessions[channelID]
	for _, raw := range submitted {
		if t.prompts.take(channelID) {
			// 口令提示后的那一行按产品口径不记录，避免把密码写进审计。
			continue
		}
		text := strings.TrimSpace(string(raw))
		if text == "" {
			continue
		}
		command, truncated := MaskCommandLine(text)
		if command == "" {
			continue
		}
		entry := store.Audit{
			Actor:  t.actor.ID,
			Role:   t.actor.Role,
			Action: TerminalInputAction,
			Target: sessionID,
			Detail: map[string]any{"command": command, "truncated": truncated, "source": "browser"},
		}
		if t.server.inputAudits == nil {
			continue
		}
		if !t.server.inputAudits.submit(entry) {
			t.server.log.Warn("终端输入审计队列已满，已丢弃一条")
		}
	}
}

// 输入被拒绝时的事件类型。不复用 terminal.error：共享 WS 客户端把任何 error 都当成断线，
// 会连带清掉通道的已发送标记；这里只拒绝一次输入，通道仍然可用。
const TypeInputBusy = "terminal.input_busy"

// inputBusyEvent 是拒绝并发输入时推送的事件，payload 沿用错误事件的 {code,message} 结构。
func inputBusyEvent(sessionID, channelID string) terminal.Envelope {
	return terminal.Message(TypeInputBusy, sessionID, channelID, map[string]any{
		"code":    "input_busy",
		"message": "当前终端正在输入，请稍后重试",
	})
}
