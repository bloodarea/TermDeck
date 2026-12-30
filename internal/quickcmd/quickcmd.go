// Package quickcmd persists global command templates and isolated user preferences.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Writes and audits commit atomically; audit records never contain command text or preference values.
package quickcmd

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"

	"termdeck/internal/auth"
	"termdeck/internal/configwarning"
	"termdeck/internal/store"
)

var ErrInvalid = errors.New("invalid command or preference")
var ErrNotFound = errors.New("command not found")

type Command struct {
	ID        string                        `json:"id"`
	Name      string                        `json:"name"`
	Command   string                        `json:"command"`
	Group     string                        `json:"group"`
	SortOrder int                           `json:"sortOrder"`
	Warnings  []configwarning.SecretWarning `json:"warnings,omitempty"`
}
type Input struct {
	Name      string `json:"name"`
	Command   string `json:"command"`
	Group     string `json:"group"`
	SortOrder int    `json:"sortOrder"`
}
type Repository struct{ st *store.Store }

func New(st *store.Store) *Repository { return &Repository{st} }
func (r *Repository) List(ctx context.Context) ([]Command, error) {
	rows, err := r.st.DB().QueryContext(ctx, `SELECT id,name,command,group_name,sort_order FROM quick_commands ORDER BY group_name,sort_order,name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Command{}
	for rows.Next() {
		var c Command
		if err = rows.Scan(&c.ID, &c.Name, &c.Command, &c.Group, &c.SortOrder); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func audit(ctx context.Context, tx store.Execer, action, id string, detail any) error {
	p, _ := auth.FromContext(ctx)
	return store.WriteAudit(ctx, tx, store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: id, Detail: detail})
}
func requireAdmin(ctx context.Context) error {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return auth.ErrUnauthorized
	}
	return auth.CheckAdmin(p)
}
func (r *Repository) Save(ctx context.Context, id string, in Input) (Command, error) {
	if err := requireAdmin(ctx); err != nil {
		return Command{}, err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || strings.TrimSpace(in.Command) == "" || len(in.Name) > 256 || len(in.Command) > 65536 || len(in.Group) > 256 || strings.ContainsRune(in.Command, 0) {
		return Command{}, ErrInvalid
	}
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return Command{}, err
	}
	defer tx.Rollback()
	action := "quick_command.update"
	now := store.Now()
	if id == "" {
		id = store.ID()
		action = "quick_command.create"
		_, err = tx.ExecContext(ctx, `INSERT INTO quick_commands(id,name,command,group_name,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, id, in.Name, in.Command, in.Group, in.SortOrder, now, now)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, `UPDATE quick_commands SET name=?,command=?,group_name=?,sort_order=?,updated_at=? WHERE id=?`, in.Name, in.Command, in.Group, in.SortOrder, now, id)
		if err == nil {
			n, e := result.RowsAffected()
			if e != nil {
				err = e
			} else if n == 0 {
				err = ErrNotFound
			}
		}
	}
	if err != nil {
		return Command{}, err
	}
	warnings := configwarning.Summarize(map[string]string{"command": in.Command})
	if err = audit(ctx, tx, action, id, configwarning.Detail(warnings)); err != nil {
		return Command{}, err
	}
	if err = tx.Commit(); err != nil {
		return Command{}, err
	}
	return Command{ID: id, Name: in.Name, Command: in.Command, Group: in.Group, SortOrder: in.SortOrder, Warnings: warnings}, nil
}
func (r *Repository) Delete(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM quick_commands WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if err = audit(ctx, tx, "quick_command.delete", id, nil); err != nil {
		return err
	}
	return tx.Commit()
}
func (r *Repository) Preferences(ctx context.Context) (map[string]any, error) {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return nil, auth.ErrUnauthorized
	}
	rows, err := r.st.DB().QueryContext(ctx, `SELECT key,value_json FROM preferences WHERE user_id=?`, p.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]any{}
	for rows.Next() {
		var key, raw string
		if err = rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var v any
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, err
		}
		out[key] = v
	}
	return out, rows.Err()
}

// ValidPreference applies the same allowlist during transactional backup restore.
func ValidPreference(key string, v any) bool { return validPreference(key, v) }
func validPreference(key string, v any) bool {
	switch key {
	case "copyOnSelect", "rightClickPaste", "enhancedDownload", "closePrompt", "sftpUploadAuto", "sftpDownloadAuto":
		_, ok := v.(bool)
		return ok
	case "terminalFontSize", "scrollback", "lineHeight", "logRetentionDays", "sftpUploadKiB", "sftpDownloadKiB", "sftpDownloadConnections":
		n, ok := v.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
		switch key {
		case "sftpUploadKiB", "sftpDownloadKiB":
			return n == math.Trunc(n) && n >= 32 && n <= 2048
		case "sftpDownloadConnections":
			return n == math.Trunc(n) && n >= 1 && n <= 64
		case "terminalFontSize":
			return n == math.Trunc(n) && n >= 12 && n <= 24
		case "scrollback":
			return n == math.Trunc(n) && n >= 1000 && n <= 100000
		case "lineHeight":
			return n >= 1 && n <= 3
		default:
			return n == math.Trunc(n) && n >= 0 && n <= 3650
		}
	case "theme", "colorScheme", "terminalFontFamily", "terminalType", "language", "defaultEncoding":
		s, ok := v.(string)
		return ok && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= 256 && strings.IndexFunc(s, unicode.IsControl) < 0
	default:
		return false
	}
}
func (r *Repository) MergePreferences(ctx context.Context, patch map[string]any) (map[string]any, error) {
	p, ok := auth.FromContext(ctx)
	if !ok {
		return nil, auth.ErrUnauthorized
	}
	if patch == nil {
		return nil, ErrInvalid
	}
	for k, v := range patch {
		if !validPreference(k, v) {
			return nil, ErrInvalid
		}
	}
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for k, v := range patch {
		raw, e := json.Marshal(v)
		if e != nil {
			return nil, e
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO preferences(user_id,key,value_json,updated_at) VALUES(?,?,?,?) ON CONFLICT(user_id,key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, p.ID, k, string(raw), store.Now()); err != nil {
			return nil, err
		}
	}
	if err = audit(ctx, tx, "preferences.update", p.ID, nil); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r.Preferences(ctx)
}
