// HTTP API for administrator-managed custom privacy rules.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Never include rule patterns in errors, logs, or audit metadata.
package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"termdeck/internal/auth"
	"termdeck/internal/privacy"
	"termdeck/internal/store"
)

// Serialize API rule mutations with their scanner snapshot publication.
var privacyRulesMu sync.Mutex

func (s *Server) handlePrivacyRules(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if auth.CheckAdmin(p) != nil {
		writeErr(w, 403, "forbidden", "仅管理员可管理隐私规则")
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/api/privacy/rules")
	if path == "" {
		if r.Method == http.MethodGet {
			rules, err := s.st.ListRedactionRules(r.Context())
			if err != nil {
				apiError(w, err)
				return
			}
			if rules == nil {
				rules = []store.RedactionRule{}
			}
			writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
			return
		}
		if r.Method != http.MethodPost {
			method(w, r, "GET, POST")
			return
		}
	} else {
		if !strings.HasPrefix(path, "/") || strings.TrimPrefix(path, "/") == "" || strings.Contains(strings.TrimPrefix(path, "/"), "/") {
			writeErr(w, 404, "not_found", "接口不存在")
			return
		}
		if r.Method != http.MethodPut && r.Method != http.MethodDelete {
			method(w, r, "PUT, DELETE")
			return
		}
	}

	privacyRulesMu.Lock()
	defer privacyRulesMu.Unlock()

	if path != "" && r.Method == http.MethodDelete {
		id := strings.TrimPrefix(path, "/")
		if err := s.st.DeleteRedactionRule(r.Context(), id, privacyRuleAudit(p, r, "privacy.rule.delete", id, nil)); err != nil {
			privacyRuleError(w, err)
			return
		}
		if err := s.reloadPrivacyRulesLocked(r.Context()); err != nil {
			s.privacyReloadFailed(w)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if path != "" {
		id := strings.TrimPrefix(path, "/")
		rules, err := s.st.ListRedactionRules(r.Context())
		if err != nil {
			apiError(w, err)
			return
		}
		found := false
		for _, rule := range rules {
			if rule.ID == id {
				found = true
				break
			}
		}
		if !found {
			writeErr(w, 404, "not_found", "隐私规则不存在")
			return
		}
	}

	var in store.RedactionRuleInput
	in.Enabled = true
	if !decode(w, r, &in) {
		return
	}
	id := ""
	action := "privacy.rule.create"
	status := http.StatusCreated
	if path != "" {
		id = strings.TrimPrefix(path, "/")
		action = "privacy.rule.update"
		status = http.StatusOK
	}
	audit := privacyRuleAudit(p, r, action, id, &in)
	rule, err := s.st.SaveRedactionRule(r.Context(), id, in, audit)
	if err != nil {
		privacyRuleError(w, err)
		return
	}
	if err := s.reloadPrivacyRulesLocked(r.Context()); err != nil {
		s.privacyReloadFailed(w)
		return
	}
	writeJSON(w, status, map[string]any{"rule": rule})
}

func privacyRuleAudit(p auth.Principal, r *http.Request, action, id string, in *store.RedactionRuleInput) store.Audit {
	detail := map[string]any{}
	if in != nil {
		detail["name"] = in.Name
		detail["kind"] = in.Kind
		detail["type"] = in.Type
	}
	return store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: id, RemoteAddr: r.RemoteAddr, Detail: detail}
}

func privacyRuleError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrInvalidRedactionRule):
		writeErr(w, 422, "invalid", err.Error())
	case errors.Is(err, store.ErrRedactionRuleNotFound):
		writeErr(w, 404, "not_found", "隐私规则不存在")
	default:
		apiError(w, err)
	}
}

func (s *Server) privacyReloadFailed(w http.ResponseWriter) {
	if s.log != nil {
		s.log.Warn("Privacy rule committed but scanner reload failed")
	}
	writeErr(w, 500, "internal", "规则已保存，但隐私扫描规则重新加载失败")
}

// reloadPrivacyRules replaces the active custom-rule snapshot with persisted rules.
// It is also used by startup before requests are served.
func (s *Server) reloadPrivacyRules(ctx context.Context) error {
	return s.reloadPrivacyRulesLocked(ctx)
}

func (s *Server) reloadPrivacyRulesLocked(ctx context.Context) error {
	rules, err := s.st.ListRedactionRules(ctx)
	if err != nil {
		return err
	}
	custom := make([]privacy.Rule, 0, len(rules))
	for _, rule := range rules {
		custom = append(custom, rule.ScannerRule())
	}
	return privacy.SetCustomRules(custom)
}
