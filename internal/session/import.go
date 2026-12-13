// Import parsing accepts configuration-only JSON and never interprets executable content.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Unknown fields are ignored; credential-bearing rows are rejected rather than persisted.
package session

import (
	"encoding/json"
	"strconv"
	"strings"
)

type ImportSkipped struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

func prepareImported(s *Session) error {
	s.Protocol = strings.ToLower(s.Protocol)
	if s.AuthType == "" && (s.Protocol == "" || s.Protocol == "ssh") {
		s.AuthType = AuthPassword
	}
	normalize(s)
	return s.Validate()
}
func parseImported(raw json.RawMessage, s *Session) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return ErrInvalid
	}
	if p, ok := fields["port"]; ok && len(p) > 0 && p[0] == '"' {
		var text string
		if json.Unmarshal(p, &text) != nil {
			return ErrInvalid
		}
		n, e := strconv.Atoi(text)
		if e != nil {
			return ErrInvalid
		}
		fields["port"], _ = json.Marshal(n)
	}
	clean, e := json.Marshal(fields)
	if e != nil {
		return ErrInvalid
	}
	return json.Unmarshal(clean, s)
}

// ParseImport accepts TermDeck envelopes and the common flat/array bare JSON forms.
func ParseImport(raw []byte) (int, []json.RawMessage, error) {
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) == nil && rows != nil {
		return 1, rows, nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || obj == nil {
		return 0, nil, ErrInvalid
	}
	version := 1
	if v, ok := obj["version"]; ok {
		if json.Unmarshal(v, &version) != nil || version != 1 {
			return 0, nil, ErrInvalid
		}
	}
	for _, key := range []string{"sessions", "connections", "hosts", "data"} {
		if v, ok := obj[key]; ok {
			if json.Unmarshal(v, &rows) != nil || rows == nil {
				return 0, nil, ErrInvalid
			}
			return version, rows, nil
		}
	}
	if _, ok := obj["host"]; ok {
		return version, []json.RawMessage{raw}, nil
	}
	return 0, nil, ErrInvalid
}
