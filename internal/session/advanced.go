// Advanced options validate transport settings and move write-only secrets into the vault patch.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Never mutate caller option maps or serialize secrets into options_json.
package session

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

type Endpoint struct {
	Type     string `json:"type"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Enabled  bool   `json:"enabled"`
}
type Advanced struct {
	X11                bool      `json:"x11"`
	Proxy              *Endpoint `json:"proxy"`
	Jump               *Endpoint `json:"jump"`
	LoginScript        string    `json:"loginScript"`
	LoginScriptDelayMs int       `json:"loginScriptDelayMs"`
	LogTranscript      bool      `json:"logTranscript"`
}

func AdvancedOptions(options map[string]any) (Advanced, error) {
	a := Advanced{LoginScriptDelayMs: 300}
	clean := normalizeEndpointPorts(options)
	raw, e := json.Marshal(clean)
	if e != nil {
		return a, ErrInvalid
	}
	if e = json.Unmarshal(raw, &a); e != nil {
		return a, ErrInvalid
	}
	if m, ok := clean["proxy"].(map[string]any); ok && len(m) == 0 {
		a.Proxy = nil
	}
	if m, ok := clean["jump"].(map[string]any); ok && len(m) == 0 {
		a.Jump = nil
	}
	if a.Jump != nil {
		if m, ok := clean["jump"].(map[string]any); ok {
			if _, ok := m["port"]; !ok {
				a.Jump.Port = 22
			}
		}
	}
	for name, ep := range map[string]*Endpoint{"proxy": a.Proxy, "jump": a.Jump} {
		if ep == nil {
			continue
		}
		disabled := name == "proxy" && !ep.Enabled && strings.TrimSpace(ep.Host) == ""
		if disabled {
			continue
		}
		if strings.TrimSpace(ep.Host) == "" || strings.ContainsAny(ep.Host, "\r\n\x00") || ep.Port < 1 || ep.Port > 65535 || strings.ContainsAny(ep.Username, "\r\n\x00") {
			return a, fmt.Errorf("%w: invalid %s endpoint", ErrInvalid, name)
		}
		if name == "proxy" && ep.Type != "socks5" && ep.Type != "http" {
			return a, ErrInvalid
		}
		if name == "jump" && strings.TrimSpace(ep.Username) == "" {
			return a, ErrInvalid
		}
	}
	if len(a.LoginScript) > 65536 || strings.ContainsRune(a.LoginScript, 0) || a.LoginScriptDelayMs < 0 || a.LoginScriptDelayMs > 10000 {
		return a, ErrInvalid
	}
	// JSON null is not a valid setting and unknown nested keys must not be silently ignored.
	for name, allowed := range map[string]map[string]bool{"proxy": {"type": true, "host": true, "port": true, "username": true, "enabled": true}, "jump": {"host": true, "port": true, "username": true}} {
		if v, ok := clean[name]; ok && v != nil {
			m, ok := v.(map[string]any)
			if !ok {
				return a, ErrInvalid
			}
			for k := range m {
				if !allowed[k] {
					return a, ErrInvalid
				}
			}
		}
	}
	for _, name := range []string{"loginScript", "loginScriptDelayMs", "logTranscript", "x11"} {
		if v, ok := options[name]; ok && v == nil {
			return a, ErrInvalid
		}
	}
	return a, nil
}

// ExtractAdvanced removes only the exact supported secret fields, rejecting other sensitive keys later.
func ExtractAdvanced(in Input) (Input, error) {
	raw, e := json.Marshal(in.Options)
	if e != nil {
		return in, ErrInvalid
	}
	var options map[string]any
	if e = json.Unmarshal(raw, &options); e != nil {
		return in, ErrInvalid
	}
	if options == nil {
		options = map[string]any{}
	}
	var patch Credential
	if in.Credential != nil {
		patch = *in.Credential
	}
	has := in.Credential != nil
	for _, pair := range []struct {
		name, key string
		dst       **string
	}{{"proxy", "password", &patch.ProxyPassword}, {"jump", "password", &patch.JumpPassword}, {"jump", "privateKey", &patch.JumpPrivateKey}} {
		v, ok := options[pair.name]
		if !ok || v == nil {
			continue
		}
		m, ok := v.(map[string]any)
		if !ok {
			return in, ErrInvalid
		}
		if v, ok := m[pair.key]; ok {
			text, ok := v.(string)
			if !ok {
				return in, ErrInvalid
			}
			if *pair.dst != nil && **pair.dst != text {
				return in, ErrInvalid
			}
			*pair.dst = &text
			delete(m, pair.key)
			has = true
		}
	}
	in.Options = options
	if has {
		in.Credential = &patch
	}
	return in, nil
}

// normalizeEndpointPorts copies options and coerces stored string/empty proxy and jump ports to numbers.
// Empty ports become 0 so disabled proxy stubs exported by earlier builds still validate.
func normalizeEndpointPorts(options map[string]any) map[string]any {
	out := make(map[string]any, len(options))
	for k, v := range options {
		out[k] = v
	}
	for _, name := range []string{"proxy", "jump"} {
		m, ok := options[name].(map[string]any)
		if !ok || m == nil {
			continue
		}
		cp := make(map[string]any, len(m))
		for k, v := range m {
			cp[k] = v
		}
		if legacy, ok := cp["user"].(string); ok {
			if _, exists := cp["username"]; !exists {
				cp["username"] = legacy
			}
			delete(cp, "user")
		}
		if raw, ok := cp["port"]; ok {
			switch value := raw.(type) {
			case string:
				text := strings.TrimSpace(value)
				if text == "" {
					cp["port"] = 0
				} else if n, err := strconv.Atoi(text); err == nil {
					cp["port"] = n
				}
			case float64:
				cp["port"] = int(value)
			}
		}
		out[name] = cp
	}
	return out
}
