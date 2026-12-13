// Backup restore validates configuration before one atomic credential-free transaction.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Restore never decrypts credentials; affected vault entries and presence flags are cleared.
package session

import (
	"context"
	"encoding/json"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/quickcmd"
	"termdeck/internal/store"
)

type Backup struct {
	Version       int                `json:"version"`
	ExportedAt    string             `json:"exportedAt,omitempty"`
	Sessions      []Session          `json:"sessions"`
	QuickCommands []quickcmd.Command `json:"quickCommands"`
	Preferences   map[string]any     `json:"preferences"`
}
type Restored struct {
	Sessions      int `json:"sessions"`
	QuickCommands int `json:"quickCommands"`
}

func clearCredential(s *Session) {
	s.CredentialRef = ""
	s.HasPassword = false
	s.HasPrivateKey = false
	s.HasPassphrase = false
	s.HasProxyPassword = false
	s.HasJumpPassword = false
}
func (r *SQLiteRepo) Restore(ctx context.Context, b Backup, mode string) (Restored, error) {
	out := Restored{}
	if e := admin(ctx); e != nil {
		return out, e
	}
	if b.Version != 1 || (mode != "merge" && mode != "replace") {
		return out, ErrInvalid
	}
	seen := map[string]bool{}
	for i := range b.Sessions {
		s := &b.Sessions[i]
		if prepareImported(s) != nil {
			return out, ErrInvalid
		}
		clearCredential(s)
		if s.ID == "" {
			s.ID = store.ID()
		}
		if seen[s.ID] {
			return out, ErrInvalid
		}
		seen[s.ID] = true
	}
	seen = map[string]bool{}
	for i := range b.QuickCommands {
		c := &b.QuickCommands[i]
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Command) == "" || len(c.Name) > 256 || len(c.Command) > 65536 || len(c.Group) > 256 || strings.ContainsRune(c.Command, 0) {
			return out, ErrInvalid
		}
		if c.ID == "" {
			c.ID = store.ID()
		}
		if seen[c.ID] {
			return out, ErrInvalid
		}
		seen[c.ID] = true
	}
	for k, v := range b.Preferences {
		if !quickcmd.ValidPreference(k, v) {
			return out, ErrInvalid
		}
	}
	tx, e := r.st.DB().BeginTx(ctx, nil)
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	p, _ := auth.FromContext(ctx)
	if mode == "replace" {
		for _, q := range []string{`DELETE FROM vault_items WHERE ref IN (SELECT credential_ref FROM sessions)`, `DELETE FROM sessions`, `DELETE FROM quick_commands`} {
			if _, e = tx.ExecContext(ctx, q); e != nil {
				return out, e
			}
		}
		if _, e = tx.ExecContext(ctx, `DELETE FROM preferences WHERE user_id=?`, p.ID); e != nil {
			return out, e
		}
	}
	now := store.Now()
	for _, s := range b.Sessions {
		// Preserve stable IDs for idempotent merge, but never preserve credential metadata.
		if _, e = tx.ExecContext(ctx, `DELETE FROM vault_items WHERE ref IN (SELECT credential_ref FROM sessions WHERE id=?)`, s.ID); e != nil {
			return out, e
		}
		options, _ := json.Marshal(s.Options)
		s.CreatedAt = now
		s.UpdatedAt = now
		s.LastConnectedAt = nil
		_, e = tx.ExecContext(ctx, `INSERT INTO sessions(`+columns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,host=excluded.host,port=excluded.port,user=excluded.user,auth_type=excluded.auth_type,group_name=excluded.group_name,color=excluded.color,remark=excluded.remark,encoding=excluded.encoding,agent_allowed=excluded.agent_allowed,sort_order=excluded.sort_order,options_json=excluded.options_json,credential_ref='',has_password=0,has_private_key=0,has_passphrase=0,has_proxy_password=0,has_jump_password=0,updated_at=excluded.updated_at,protocol=excluded.protocol`, s.ID, s.Name, s.Host, s.Port, s.User, s.AuthType, s.Group, s.Color, s.Remark, s.Encoding, s.AgentAllowed, s.SortOrder, string(options), "", false, false, false, false, false, now, now, nil, s.Protocol)
		if e != nil {
			return out, e
		}
		out.Sessions++
	}
	for _, c := range b.QuickCommands {
		_, e = tx.ExecContext(ctx, `INSERT INTO quick_commands(id,name,command,group_name,sort_order,created_at,updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,command=excluded.command,group_name=excluded.group_name,sort_order=excluded.sort_order,updated_at=excluded.updated_at`, c.ID, c.Name, c.Command, c.Group, c.SortOrder, now, now)
		if e != nil {
			return out, e
		}
		out.QuickCommands++
	}
	for k, v := range b.Preferences {
		raw, _ := json.Marshal(v)
		if _, e = tx.ExecContext(ctx, `INSERT INTO preferences(user_id,key,value_json,updated_at) VALUES(?,?,?,?) ON CONFLICT(user_id,key) DO UPDATE SET value_json=excluded.value_json,updated_at=excluded.updated_at`, p.ID, k, string(raw), now); e != nil {
			return out, e
		}
	}
	if e = audit(ctx, tx, "backup.restore", ""); e != nil {
		return out, e
	}
	e = tx.Commit()
	return out, e
}
