// Advanced terminal factory attaches output-only transcripts and cancellable login scripts.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Vault values are passed solely to redaction; scripts and credentials never enter audit details.
package api

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"termdeck/internal/auth"
	"termdeck/internal/privacy"
	"termdeck/internal/session"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
	"termdeck/internal/terminal"
	"termdeck/internal/transcript"
)

func (s *Server) logDir() string { return filepath.Join(filepath.Dir(s.cfg.DBPath), "logs") }
func (s *Server) advancedFactory(next terminal.Factory) terminal.Factory {
	return func(ctx context.Context, id string, cols, rows int, out io.Writer) (terminal.Channel, error) {
		saved, e := s.sessions.Get(ctx, id)
		if e != nil {
			return nil, e
		}
		opts, e := session.AdvancedOptions(saved.Options)
		if e != nil {
			return nil, e
		}
		var log *transcript.Writer
		if opts.LogTranscript {
			secrets := []string{}
			if saved.Protocol == "" || saved.Protocol == "ssh" {
				cred, e := s.sessions.Credentials(ctx, id)
				if e != nil {
					return nil, e
				}
				seen := make(map[string]struct{})
				addSecret := func(value string, trim bool) {
					if trim {
						value = strings.TrimSpace(value)
					}
					if strings.TrimSpace(value) == "" {
						return
					}
					if utf8.RuneCountInString(value) < 2 {
						return
					}
					if _, exists := seen[value]; exists {
						return
					}
					seen[value] = struct{}{}
					secrets = append(secrets, value)
				}
				for _, p := range []*string{cred.Password, cred.PrivateKey, cred.Passphrase, cred.ProxyPassword, cred.JumpPassword, cred.JumpPrivateKey} {
					if p != nil && *p != "" {
						addSecret(*p, false)
						if strings.Contains(*p, "\n") {
							for _, line := range strings.Split(*p, "\n") {
								addSecret(line, true)
							}
						}
					}
				}
			}
			scanner, scanErr := privacy.New(privacy.Options{PII: true, PersonNames: true, Custom: privacy.Rules(), Secrets: secrets})
			if scanErr != nil {
				if s.log != nil {
					s.log.Warn("会话日志隐私扫描器初始化失败，使用默认规则")
				}
				scanner = privacy.Default()
			}
			log, e = transcript.NewWithScanner(s.logDir(), id, scanner)
			if e != nil {
				return nil, &sshhub.Error{Code: "transcript_failed", Message: "无法创建会话日志"}
			}
			out = io.MultiWriter(out, log)
		}
		c, e := next(ctx, id, cols, rows, out)
		if e != nil {
			if log != nil {
				_ = log.Close()
			}
			return nil, e
		}
		wrapped := &advancedChannel{Channel: c, log: log, onClose: func() { s.forwards.CloseSession(id) }}
		context.AfterFunc(ctx, func() { _ = wrapped.Close() })
		if opts.LoginScript != "" {
			p, _ := auth.FromContext(ctx)
			e = terminal.ApplyLoginScriptContext(ctx, c, opts.LoginScript, time.Duration(opts.LoginScriptDelayMs)*time.Millisecond)
			result := "ok"
			if e != nil {
				result = "failed"
			}
			auditErr := s.st.Audit(context.WithoutCancel(ctx), store.Audit{Actor: p.ID, Role: p.Role, Action: "session.login_script", Target: id, Result: result})
			if e != nil || auditErr != nil {
				_ = wrapped.Close()
				return nil, &sshhub.Error{Code: "login_script_failed", Message: "登录脚本发送失败或已取消"}
			}
		}
		return wrapped, nil
	}
}

type advancedChannel struct {
	terminal.Channel
	log     *transcript.Writer
	once    sync.Once
	onClose func()
}

func (c *advancedChannel) Close() error {
	var e error
	c.once.Do(func() {
		e = c.Channel.Close()
		if c.onClose != nil {
			c.onClose()
		}
		if c.log != nil {
			_ = c.log.Close()
		}
	})
	return e
}
func (c *advancedChannel) Wait() error { e := c.Channel.Wait(); _ = c.Close(); return e }
