// SSH REST probes and explicit host-key trust use authorized session configuration only.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Trust accepts only a recently observed fingerprint; no credentials enter response or audit.
package api

import (
	"errors"
	"net/http"
	"strings"

	"termdeck/internal/auth"
	"termdeck/internal/localterm"
	"termdeck/internal/serial"
	"termdeck/internal/session"
	sshhub "termdeck/internal/ssh"
	"termdeck/internal/store"
	"termdeck/internal/telnet"
)

func (s *Server) handleSSHRoute(w http.ResponseWriter, r *http.Request) bool {
	path := strings.TrimPrefix(r.URL.Path, "/api/sessions/")
	if path == "test" {
		if method(w, r, "POST") {
			s.handleSSHTest(w, r)
		}
		return true
	}
	parts := strings.Split(path, "/")
	if len(parts) != 2 || (parts[1] != "trust-hostkey" && parts[1] != "hostkey") {
		return false
	}
	saved, err := s.sessions.Get(r.Context(), parts[0])
	if err != nil {
		apiError(w, err)
		return true
	}
	if saved.Protocol != "" && saved.Protocol != "ssh" {
		writeErr(w, 422, "invalid", "主机密钥仅支持 SSH 会话")
		return true
	}
	if parts[1] == "hostkey" && r.Method == "GET" {
		keys, err := s.st.KnownHosts(r.Context(), saved.Host, saved.Port)
		if err != nil {
			apiError(w, err)
			return true
		}
		k := store.KnownHost{Host: saved.Host, Port: saved.Port}
		if len(keys) > 0 {
			k = keys[0]
		}
		writeJSON(w, 200, map[string]any{"known": len(keys) > 0, "host": k.Host, "port": k.Port, "keyType": k.KeyType, "fingerprint": k.Fingerprint})
		return true
	}
	want := "POST"
	replace := parts[1] == "hostkey"
	if replace {
		want = "PUT"
	}
	if !method(w, r, want) {
		return true
	}
	var k store.KnownHost
	if !decode(w, r, &k) {
		return true
	}
	a, _ := session.AdvancedOptions(saved.Options)
	matches := k.Host == saved.Host && k.Port == saved.Port
	if a.Jump != nil {
		matches = matches || k.Host == a.Jump.Host && k.Port == a.Jump.Port
	}
	if !matches || k.KeyType == "" || k.Fingerprint == "" {
		writeErr(w, 422, "invalid", "主机密钥与会话不一致")
		return true
	}
	observed, ok := s.hub.Pending(k)
	if !ok {
		writeErr(w, 409, "conflict", "主机密钥确认已过期，请重新连接或测试")
		return true
	}
	p, _ := auth.FromContext(r.Context())
	action := "hostkey.trust"
	if replace {
		action = "hostkey.replace"
	}
	err = s.st.SaveKnownHost(r.Context(), observed, replace, store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: saved.ID, RemoteAddr: r.RemoteAddr})
	if errors.Is(err, store.ErrHostKeyConflict) {
		writeErr(w, 409, "conflict", "已有主机密钥，请使用显式替换")
		return true
	}
	if err != nil {
		apiError(w, err)
		return true
	}
	if replace {
		_ = s.hub.Close(saved.ID)
	}
	w.WriteHeader(204)
	return true
}
func (s *Server) handleSSHTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Options    map[string]any      `json:"options"`
		Protocol   string              `json:"protocol"`
		Host       string              `json:"host"`
		Port       int                 `json:"port"`
		User       string              `json:"user"`
		AuthType   session.AuthType    `json:"authType"`
		Credential *session.Credential `json:"credential"`
		SessionID  string              `json:"sessionId"`
	}
	if !decode(w, r, &in) {
		return
	}
	target := session.Session{Name: "连接测试", Protocol: in.Protocol, Options: in.Options, Host: in.Host, Port: in.Port, User: in.User, AuthType: in.AuthType}
	cred := session.Credential{}
	fail := func(err error) {
		e := sshhub.PublicError(err)
		writeJSON(w, 200, map[string]any{"ok": false, "error": e})
	}
	if in.SessionID != "" {
		saved, err := s.sessions.Get(r.Context(), in.SessionID)
		if err != nil {
			fail(err)
			return
		}
		if target.Protocol == "" {
			target.Protocol = saved.Protocol
		}
		if target.Options == nil {
			target.Options = saved.Options
		}
		if target.Host == "" {
			target.Host = saved.Host
		}
		if target.Port == 0 {
			target.Port = saved.Port
		}
		if target.User == "" {
			target.User = saved.User
		}
		if target.AuthType == "" {
			target.AuthType = saved.AuthType
		}
		if target.Protocol == "" || target.Protocol == "ssh" {
			cred, err = s.sessions.Credentials(r.Context(), saved.ID)
			if err != nil {
				fail(err)
				return
			}
		}
	}
	extracted, extractErr := session.ExtractAdvanced(session.Input{Session: target, Credential: in.Credential})
	if extractErr != nil {
		writeErr(w, 422, "invalid", "连接参数无效")
		return
	}
	target = extracted.Session
	in.Credential = extracted.Credential
	if in.Credential != nil {
		p := in.Credential
		if p.Password != nil {
			cred.Password = p.Password
		}
		if p.PrivateKey != nil {
			cred.PrivateKey = p.PrivateKey
		}
		if p.Passphrase != nil {
			cred.Passphrase = p.Passphrase
		}
		if p.ProxyPassword != nil {
			cred.ProxyPassword = p.ProxyPassword
		}
		if p.JumpPassword != nil {
			cred.JumpPassword = p.JumpPassword
		}
		if p.JumpPrivateKey != nil {
			cred.JumpPrivateKey = p.JumpPrivateKey
		}
	}
	if err := target.Validate(); err != nil {
		fail(err)
		return
	}
	if target.Protocol != "" && target.Protocol != "ssh" {
		if in.Credential != nil {
			fail(session.ErrInvalid)
			return
		}
		var err error
		code := "connect_failed"
		switch target.Protocol {
		case "telnet":
			err = telnet.Probe(r.Context(), target.Host, target.Port)
		case "serial":
			code = "serial_unavailable"
			err = serial.Probe(r.Context(), target.Options)
		case "local":
			code = "local_unavailable"
			err = localterm.Check(target.Options)
		}
		out := map[string]any{"ok": err == nil, "fingerprint": nil}
		if err != nil {
			out["error"] = &sshhub.Error{Code: code, Message: err.Error()}
		}
		writeJSON(w, 200, out)
		return
	}
	k, err := s.hub.Test(r.Context(), target, cred)
	out := map[string]any{"ok": err == nil}
	if k.Fingerprint != "" {
		out["fingerprint"] = k.Fingerprint
		out["keyType"] = k.KeyType
	}
	if err != nil {
		out["error"] = sshhub.PublicError(err)
	}
	writeJSON(w, 200, out)
}
