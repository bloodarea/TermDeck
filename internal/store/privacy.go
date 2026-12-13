// Persists validated custom privacy rules and their audit trail.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Rule patterns must never enter errors or audit details; validation runs under the write transaction.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"termdeck/internal/privacy"
)

var (
	ErrInvalidRedactionRule  = errors.New("invalid redaction rule")
	ErrRedactionRuleNotFound = errors.New("redaction rule not found")
)

var redactionKindPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,23}$`)

type RedactionRuleInput struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	Type            string `json:"type"`
	Pattern         string `json:"pattern"`
	CaseInsensitive bool   `json:"caseInsensitive"`
	WholeWord       bool   `json:"wholeWord"`
	Action          string `json:"action"`
	Enabled         bool   `json:"enabled"`
	SortOrder       int    `json:"sortOrder"`
}

type RedactionRule struct {
	ID string `json:"id"`
	RedactionRuleInput
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// ScannerRule converts validated persisted rule data to the scanner representation.
func (r RedactionRule) ScannerRule() privacy.Rule {
	return privacy.Rule{
		Name: r.Name, Kind: r.Kind, Type: r.Type, Pattern: r.Pattern,
		CaseInsensitive: r.CaseInsensitive, WholeWord: r.WholeWord,
		Action: parsePrivacyAction(r.Action), Enabled: r.Enabled,
	}
}

func parsePrivacyAction(action string) privacy.Action {
	switch action {
	case "mask":
		return privacy.Mask
	case "warn":
		return privacy.Warn
	case "allow":
		return privacy.Allow
	case "block":
		return privacy.Block
	default:
		return -1
	}
}

// migrateRedactionRules installs the rule table in the caller's migration transaction.
func migrateRedactionRules(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE IF NOT EXISTS redaction_rules (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		kind TEXT NOT NULL,
		type TEXT NOT NULL,
		pattern TEXT NOT NULL,
		case_insensitive INTEGER NOT NULL DEFAULT 0,
		whole_word INTEGER NOT NULL DEFAULT 0,
		action TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		sort_order INTEGER NOT NULL DEFAULT 0,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`CREATE INDEX IF NOT EXISTS idx_redaction_rules_order ON redaction_rules(sort_order,created_at,id)`)
	return err
}

func (s *Store) ListRedactionRules(ctx context.Context) ([]RedactionRule, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id,name,kind,type,pattern,case_insensitive,whole_word,action,enabled,sort_order,created_at,updated_at FROM redaction_rules ORDER BY sort_order,created_at,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]RedactionRule, 0)
	for rows.Next() {
		var r RedactionRule
		var caseInsensitive, wholeWord, enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.Kind, &r.Type, &r.Pattern, &caseInsensitive, &wholeWord, &r.Action, &enabled, &r.SortOrder, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.CaseInsensitive = caseInsensitive != 0
		r.WholeWord = wholeWord != 0
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) SaveRedactionRule(ctx context.Context, id string, in RedactionRuleInput, audits ...Audit) (RedactionRule, error) {
	creating := id == ""
	if creating {
		id = ID()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RedactionRule{}, err
	}
	defer tx.Rollback()

	var createdAt string
	lookupErr := tx.QueryRowContext(ctx, `SELECT created_at FROM redaction_rules WHERE id=?`, id).Scan(&createdAt)
	missing := errors.Is(lookupErr, sql.ErrNoRows)
	if missing && !creating {
		return RedactionRule{}, ErrRedactionRuleNotFound
	}
	if lookupErr != nil && !missing {
		return RedactionRule{}, lookupErr
	}
	if creating {
		createdAt = Now()
	}
	if err := validateRedactionRulesTx(ctx, tx, id, in); err != nil {
		return RedactionRule{}, err
	}
	updatedAt := Now()
	_, err = tx.ExecContext(ctx, `INSERT INTO redaction_rules(id,name,kind,type,pattern,case_insensitive,whole_word,action,enabled,sort_order,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name,kind=excluded.kind,type=excluded.type,pattern=excluded.pattern,
		case_insensitive=excluded.case_insensitive,whole_word=excluded.whole_word,action=excluded.action,enabled=excluded.enabled,
		sort_order=excluded.sort_order,updated_at=excluded.updated_at`, id, in.Name, in.Kind, in.Type, in.Pattern, boolInt(in.CaseInsensitive), boolInt(in.WholeWord), in.Action, boolInt(in.Enabled), in.SortOrder, createdAt, updatedAt)
	if err != nil {
		return RedactionRule{}, err
	}
	if err := writeRuleAudit(ctx, tx, audits, id, in, creating); err != nil {
		return RedactionRule{}, err
	}
	if err := tx.Commit(); err != nil {
		return RedactionRule{}, err
	}
	return RedactionRule{ID: id, RedactionRuleInput: in, CreatedAt: createdAt, UpdatedAt: updatedAt}, nil
}

func (s *Store) DeleteRedactionRule(ctx context.Context, id string, audits ...Audit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var in RedactionRuleInput
	err = tx.QueryRowContext(ctx, `SELECT name,kind,type FROM redaction_rules WHERE id=?`, id).Scan(&in.Name, &in.Kind, &in.Type)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrRedactionRuleNotFound
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM redaction_rules WHERE id=?`, id); err != nil {
		return err
	}
	if err := writeRuleAudit(ctx, tx, audits, id, in, false, "privacy.rule.delete"); err != nil {
		return err
	}
	return tx.Commit()
}

func writeRuleAudit(ctx context.Context, tx *sql.Tx, audits []Audit, id string, in RedactionRuleInput, creating bool, forcedAction ...string) error {
	a := Audit{}
	if len(audits) > 0 {
		a = audits[0]
	}
	a.Action = "privacy.rule.update"
	if creating {
		a.Action = "privacy.rule.create"
	}
	if len(forcedAction) > 0 {
		a.Action = forcedAction[0]
	}
	a.Target = id
	// Replace the caller's detail completely; only safe identifying metadata is recorded.
	a.Detail = map[string]any{"id": id, "name": in.Name, "kind": in.Kind, "type": in.Type}
	return WriteAudit(ctx, tx, a)
}

func validateRedactionRulesTx(ctx context.Context, tx *sql.Tx, replaceID string, in RedactionRuleInput) error {
	if strings.TrimSpace(in.Name) == "" || utf8.RuneCountInString(in.Name) < 1 || utf8.RuneCountInString(in.Name) > 64 {
		return invalidRedactionRule("name must be 1-64 characters")
	}
	if !redactionKindPattern.MatchString(in.Kind) {
		return invalidRedactionRule("kind has invalid format")
	}
	if in.Type != "word" && in.Type != "prefix" && in.Type != "regex" {
		return invalidRedactionRule("type is unsupported")
	}
	action := parsePrivacyAction(in.Action)
	if action < privacy.Mask || action > privacy.Block {
		return invalidRedactionRule("action is unsupported")
	}

	rows, err := tx.QueryContext(ctx, `SELECT name,kind,type,pattern,case_insensitive,whole_word,action,enabled FROM redaction_rules WHERE id<>? ORDER BY id`, replaceID)
	if err != nil {
		return err
	}
	rules := make([]privacy.Rule, 0, 33)
	for rows.Next() {
		var r privacy.Rule
		var ci, ww, enabled int
		var actionName string
		if err := rows.Scan(&r.Name, &r.Kind, &r.Type, &r.Pattern, &ci, &ww, &actionName, &enabled); err != nil {
			rows.Close()
			return err
		}
		r.CaseInsensitive, r.WholeWord, r.Enabled = ci != 0, ww != 0, enabled != 0
		r.Action = parsePrivacyAction(actionName)
		rules = append(rules, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	rules = append(rules, privacy.Rule{Name: in.Name, Kind: in.Kind, Type: in.Type, Pattern: in.Pattern, CaseInsensitive: in.CaseInsensitive, WholeWord: in.WholeWord, Action: action, Enabled: in.Enabled})
	if _, err := privacy.New(privacy.Options{Custom: rules}); err != nil {
		message := "rule pattern is invalid"
		if strings.Contains(err.Error(), "too many custom rules") {
			message = "at most 32 rules are allowed"
		}
		return invalidRedactionRule(message)
	}
	return nil
}

func invalidRedactionRule(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalidRedactionRule, message)
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
