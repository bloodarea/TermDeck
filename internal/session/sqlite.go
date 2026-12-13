// SQLiteRepo persists session configuration separately from encrypted credentials.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Mutations and audits commit together; credential omission preserves all stored secrets.
package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"termdeck/internal/auth"
	"termdeck/internal/configwarning"
	"termdeck/internal/store"
	"termdeck/internal/vault"
)

type Credential struct {
	Password       *string `json:"password,omitempty"`
	PrivateKey     *string `json:"privateKey,omitempty"`
	Passphrase     *string `json:"passphrase,omitempty"`
	ProxyPassword  *string `json:"proxyPassword,omitempty"`
	JumpPassword   *string `json:"jumpPassword,omitempty"`
	JumpPrivateKey *string `json:"jumpPrivateKey,omitempty"`
}
type Input struct {
	Session
	Credential *Credential `json:"credential,omitempty"`
}
type Filter struct {
	Query string
	Group *string
}
type SQLiteRepo struct {
	st *store.Store
	v  vault.Vault
}

func NewSQLiteRepo(st *store.Store, v vault.Vault) *SQLiteRepo { return &SQLiteRepo{st: st, v: v} }

const columns = `id,name,host,port,user,auth_type,group_name,color,remark,encoding,agent_allowed,sort_order,options_json,credential_ref,has_password,has_private_key,has_passphrase,has_proxy_password,has_jump_password,created_at,updated_at,last_connected_at,protocol`

type scanner interface{ Scan(...any) error }

func scan(row scanner) (Session, error) {
	var s Session
	var options string
	err := row.Scan(&s.ID, &s.Name, &s.Host, &s.Port, &s.User, &s.AuthType, &s.Group, &s.Color, &s.Remark, &s.Encoding, &s.AgentAllowed, &s.SortOrder, &options, &s.CredentialRef, &s.HasPassword, &s.HasPrivateKey, &s.HasPassphrase, &s.HasProxyPassword, &s.HasJumpPassword, &s.CreatedAt, &s.UpdatedAt, &s.LastConnectedAt, &s.Protocol)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	if err = json.Unmarshal([]byte(options), &s.Options); err != nil {
		return s, err
	}
	if s.Options == nil {
		s.Options = map[string]any{}
	}
	return s, nil
}
func authorize(ctx context.Context, s Session) error {
	if p, ok := auth.FromContext(ctx); ok {
		return auth.CheckSession(p, s.AgentAllowed)
	}
	return nil
}
func admin(ctx context.Context) error {
	if p, ok := auth.FromContext(ctx); ok {
		return auth.CheckAdmin(p)
	}
	return nil
}
func audit(ctx context.Context, tx store.Execer, action, id string) error {
	p, _ := auth.FromContext(ctx)
	return store.WriteAudit(ctx, tx, store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: id})
}
func auditConfig(ctx context.Context, tx store.Execer, action, id string, warnings []configwarning.SecretWarning) error {
	p, _ := auth.FromContext(ctx)
	return store.WriteAudit(ctx, tx, store.Audit{Actor: p.ID, Role: p.Role, Action: action, Target: id, Detail: configwarning.Detail(warnings)})
}

// ConfigWarnings summarizes sensitive values in fields persisted on a session.
func ConfigWarnings(s Session) []configwarning.SecretWarning {
	fields := map[string]string{"name": s.Name, "remark": s.Remark}
	for _, key := range []string{"loginScript", "presetScript"} {
		if text, ok := s.Options[key].(string); ok {
			fields[key] = text
		}
	}
	return configwarning.Summarize(fields)
}
func (r *SQLiteRepo) List(ctx context.Context) ([]Session, error) {
	return r.ListFiltered(ctx, Filter{})
}
func (r *SQLiteRepo) ListFiltered(ctx context.Context, f Filter) ([]Session, error) {
	query := `SELECT ` + columns + ` FROM sessions WHERE 1=1`
	args := []any{}
	if f.Query != "" {
		query += ` AND (instr(lower(name),lower(?))>0 OR instr(lower(host),lower(?))>0 OR instr(lower(user),lower(?))>0)`
		args = append(args, f.Query, f.Query, f.Query)
	}
	if f.Group != nil {
		query += ` AND group_name=?`
		args = append(args, *f.Group)
	}
	// List exposes only authorized rows; direct access to a disallowed ID returns 403.
	if p, ok := auth.FromContext(ctx); ok && (p.Role == "agent" || p.AgentScoped) {
		query += ` AND agent_allowed=1`
	}
	query += ` ORDER BY group_name,sort_order,name,id`
	rows, err := r.st.DB().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		s, e := scan(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
func (r *SQLiteRepo) Get(ctx context.Context, id string) (Session, error) {
	s, err := scan(r.st.DB().QueryRowContext(ctx, `SELECT `+columns+` FROM sessions WHERE id=?`, id))
	if err == nil {
		err = authorize(ctx, s)
	}
	return s, err
}
func normalize(s *Session) {
	if s.Protocol == "" {
		s.Protocol = "ssh"
	}
	if s.Protocol != "ssh" {
		s.AuthType = ""
		if s.Protocol == "serial" || s.Protocol == "local" {
			s.Host = ""
			s.User = ""
			s.Port = 0
		}
	}
	if s.Encoding == "" {
		s.Encoding = "utf-8"
	}
	if s.Options == nil {
		s.Options = map[string]any{}
	}
}
func (r *SQLiteRepo) Create(ctx context.Context, s Session) (Session, error) {
	return r.CreateWithCredential(ctx, Input{Session: s})
}
func (r *SQLiteRepo) CreateWithCredential(ctx context.Context, in Input) (Session, error) {
	return r.create(ctx, in, store.ID())
}
func (r *SQLiteRepo) create(ctx context.Context, in Input, id string) (Session, error) {
	var err error
	in, err = ExtractAdvanced(in)
	if err != nil {
		return Session{}, err
	}
	s := in.Session
	s.ID = id
	s.CredentialRef = ""
	s.HasPassword = false
	s.HasPrivateKey = false
	s.HasPassphrase = false
	s.HasProxyPassword = false
	s.HasJumpPassword = false
	s.LastConnectedAt = nil
	s.CreatedAt = store.Now()
	s.UpdatedAt = s.CreatedAt
	normalize(&s)
	if err := s.Validate(); err != nil {
		return Session{}, err
	}
	if err := authorize(ctx, s); err != nil {
		return Session{}, err
	}
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	if err = r.saveCredential(ctx, tx, &s, in.Credential); err != nil {
		return Session{}, err
	}
	options, err := json.Marshal(s.Options)
	if err != nil {
		return Session{}, ErrInvalid
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO sessions(`+columns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, s.ID, s.Name, s.Host, s.Port, s.User, s.AuthType, s.Group, s.Color, s.Remark, s.Encoding, s.AgentAllowed, s.SortOrder, string(options), s.CredentialRef, s.HasPassword, s.HasPrivateKey, s.HasPassphrase, s.HasProxyPassword, s.HasJumpPassword, s.CreatedAt, s.UpdatedAt, s.LastConnectedAt, s.Protocol)
	if err != nil {
		return Session{}, err
	}
	warnings := ConfigWarnings(s)
	if err = auditConfig(ctx, tx, "session.create", s.ID, warnings); err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	return s, nil
}
func (r *SQLiteRepo) Update(ctx context.Context, s Session) error {
	_, err := r.UpdateWithCredential(ctx, s.ID, Input{Session: s})
	return err
}
func (r *SQLiteRepo) UpdateWithCredential(ctx context.Context, id string, in Input) (Session, error) {
	return r.update(ctx, id, in, nil)
}
func (r *SQLiteRepo) update(ctx context.Context, id string, in Input, patch *Patch) (Session, error) {
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	old, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM sessions WHERE id=?`, id))
	if err != nil {
		return Session{}, err
	}
	if err = authorize(ctx, old); err != nil {
		return Session{}, err
	}
	in, err = ExtractAdvanced(in)
	if err != nil {
		return Session{}, err
	}
	s := in.Session
	if patch != nil {
		s = old
		applyPatch(&s, *patch)
	}
	s.ID = id
	s.CreatedAt = old.CreatedAt
	s.UpdatedAt = store.Now()
	s.LastConnectedAt = old.LastConnectedAt
	s.CredentialRef = old.CredentialRef
	s.HasPassword = old.HasPassword
	s.HasPrivateKey = old.HasPrivateKey
	s.HasPassphrase = old.HasPassphrase
	s.HasProxyPassword = old.HasProxyPassword
	s.HasJumpPassword = old.HasJumpPassword
	normalize(&s)
	if err = s.Validate(); err != nil {
		return Session{}, err
	}
	if err = authorize(ctx, s); err != nil {
		return Session{}, err
	}
	if err = r.saveCredential(ctx, tx, &s, in.Credential); err != nil {
		return Session{}, err
	}
	if err = updateRow(ctx, tx, s); err != nil {
		return Session{}, err
	}
	warnings := ConfigWarnings(s)
	if err = auditConfig(ctx, tx, "session.update", id, warnings); err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	return s, nil
}
func updateRow(ctx context.Context, tx *sql.Tx, s Session) error {
	options, err := json.Marshal(s.Options)
	if err != nil {
		return ErrInvalid
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET name=?,host=?,port=?,user=?,auth_type=?,group_name=?,color=?,remark=?,encoding=?,agent_allowed=?,sort_order=?,options_json=?,credential_ref=?,has_password=?,has_private_key=?,has_passphrase=?,has_proxy_password=?,has_jump_password=?,updated_at=?,protocol=? WHERE id=?`, s.Name, s.Host, s.Port, s.User, s.AuthType, s.Group, s.Color, s.Remark, s.Encoding, s.AgentAllowed, s.SortOrder, string(options), s.CredentialRef, s.HasPassword, s.HasPrivateKey, s.HasPassphrase, s.HasProxyPassword, s.HasJumpPassword, s.UpdatedAt, s.Protocol, s.ID)
	return err
}
func (r *SQLiteRepo) saveCredential(ctx context.Context, tx *sql.Tx, s *Session, patch *Credential) error {
	if s.Protocol != "ssh" && s.Protocol != "" {
		if patch != nil {
			return fmt.Errorf("%w: non-SSH sessions do not accept credentials", ErrInvalid)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM vault_items WHERE ref=?`, s.CredentialRef); err != nil {
			return err
		}
		s.CredentialRef = ""
		s.HasPassword, s.HasPrivateKey, s.HasPassphrase, s.HasProxyPassword, s.HasJumpPassword = false, false, false, false, false
		return nil
	}
	if patch == nil {
		return nil
	}
	if r.v == nil || !r.v.IsUnlocked() {
		return vault.ErrLocked
	}
	current := Credential{}
	if s.CredentialRef != "" {
		var nonce, ciphertext []byte
		if err := tx.QueryRowContext(ctx, `SELECT nonce,ciphertext FROM vault_items WHERE ref=?`, s.CredentialRef).Scan(&nonce, &ciphertext); err != nil {
			return err
		}
		plain, err := r.v.Decrypt(append(nonce, ciphertext...))
		if err != nil {
			return err
		}
		if err = json.Unmarshal(plain, &current); err != nil {
			return err
		}
		for i := range plain {
			plain[i] = 0
		}
	}
	if patch.Password != nil {
		current.Password = patch.Password
	}
	if patch.PrivateKey != nil {
		current.PrivateKey = patch.PrivateKey
	}
	if patch.Passphrase != nil {
		current.Passphrase = patch.Passphrase
	}
	if patch.ProxyPassword != nil {
		current.ProxyPassword = patch.ProxyPassword
	}
	if patch.JumpPassword != nil {
		current.JumpPassword = patch.JumpPassword
	}
	if patch.JumpPrivateKey != nil {
		current.JumpPrivateKey = patch.JumpPrivateKey
	}
	s.HasProxyPassword = current.ProxyPassword != nil && *current.ProxyPassword != ""
	s.HasJumpPassword = current.JumpPassword != nil && *current.JumpPassword != ""
	s.HasPassword = current.Password != nil && *current.Password != ""
	s.HasPrivateKey = current.PrivateKey != nil && *current.PrivateKey != ""
	s.HasPassphrase = current.Passphrase != nil && *current.Passphrase != ""
	if !s.HasPassword && !s.HasPrivateKey && !s.HasPassphrase && !s.HasProxyPassword && !s.HasJumpPassword && (current.JumpPrivateKey == nil || *current.JumpPrivateKey == "") {
		if _, err := tx.ExecContext(ctx, `DELETE FROM vault_items WHERE ref=?`, s.CredentialRef); err != nil {
			return err
		}
		s.CredentialRef = ""
		return nil
	}
	plain, err := json.Marshal(current)
	if err != nil {
		return err
	}
	sealed, err := r.v.Encrypt(plain)
	for i := range plain {
		plain[i] = 0
	}
	if err != nil {
		return err
	}
	if len(sealed) < 12 {
		return errors.New("invalid ciphertext")
	}
	s.CredentialRef = "vault://host/" + s.ID
	_, err = tx.ExecContext(ctx, `INSERT INTO vault_items(ref,nonce,ciphertext,created_at,updated_at) VALUES(?,?,?,?,?) ON CONFLICT(ref) DO UPDATE SET nonce=excluded.nonce,ciphertext=excluded.ciphertext,updated_at=excluded.updated_at`, s.CredentialRef, sealed[:12], sealed[12:], store.Now(), store.Now())
	return err
}

// Credentials is backend-only; callers must never serialize its return value to HTTP.
func (r *SQLiteRepo) Credentials(ctx context.Context, id string) (Credential, error) {
	s, err := r.Get(ctx, id)
	if err != nil {
		return Credential{}, err
	}
	if r.v == nil || !r.v.IsUnlocked() {
		return Credential{}, vault.ErrLocked
	}
	if s.CredentialRef == "" {
		return Credential{}, nil
	}
	var nonce, data []byte
	if err = r.st.DB().QueryRowContext(ctx, `SELECT nonce,ciphertext FROM vault_items WHERE ref=?`, s.CredentialRef).Scan(&nonce, &data); err != nil {
		return Credential{}, err
	}
	plain, err := r.v.Decrypt(append(nonce, data...))
	if err != nil {
		return Credential{}, err
	}
	defer func() {
		for i := range plain {
			plain[i] = 0
		}
	}()
	var c Credential
	err = json.Unmarshal(plain, &c)
	return c, err
}
func (r *SQLiteRepo) Delete(ctx context.Context, id string) error {
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM sessions WHERE id=?`, id))
	if err != nil {
		return err
	}
	if err = authorize(ctx, s); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM vault_items WHERE ref=?`, s.CredentialRef); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM sessions WHERE id=?`, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, "session.delete", id); err != nil {
		return err
	}
	return tx.Commit()
}

type Patch struct {
	Name         *string `json:"name"`
	Color        *string `json:"color"`
	Group        *string `json:"group"`
	Remark       *string `json:"remark"`
	AgentAllowed *bool   `json:"agentAllowed"`
	Encoding     *string `json:"encoding"`
}

func (r *SQLiteRepo) Patch(ctx context.Context, id string, p Patch) (Session, error) {
	return r.update(ctx, id, Input{}, &p)
}
func applyPatch(s *Session, p Patch) {
	if p.Name != nil {
		s.Name = *p.Name
	}
	if p.Color != nil {
		s.Color = *p.Color
	}
	if p.Group != nil {
		s.Group = *p.Group
	}
	if p.Remark != nil {
		s.Remark = *p.Remark
	}
	if p.AgentAllowed != nil {
		s.AgentAllowed = *p.AgentAllowed
	}
	if p.Encoding != nil {
		s.Encoding = *p.Encoding
	}
}
func (r *SQLiteRepo) Clone(ctx context.Context, id, name string) (Session, error) {
	s, err := r.Get(ctx, id)
	if err != nil {
		return Session{}, err
	}
	if name == "" {
		name = s.Name + " (copy)"
	}
	s.Name = name
	return r.Create(ctx, s)
}
func (r *SQLiteRepo) Reorder(ctx context.Context, group string, ids []string) ([]Session, error) {
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	seen := map[string]bool{}
	for i, id := range ids {
		if seen[id] {
			return nil, ErrInvalid
		}
		seen[id] = true
		s, e := scan(tx.QueryRowContext(ctx, `SELECT `+columns+` FROM sessions WHERE id=?`, id))
		if e != nil {
			return nil, e
		}
		if e = authorize(ctx, s); e != nil {
			return nil, e
		}
		if s.Group != group {
			return nil, ErrInvalid
		}
		if _, err = tx.ExecContext(ctx, `UPDATE sessions SET sort_order=?,updated_at=? WHERE id=?`, i, store.Now(), id); err != nil {
			return nil, err
		}
	}
	if err = audit(ctx, tx, "session.reorder", ""); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r.ListFiltered(ctx, Filter{Group: &group})
}

type Export struct {
	Version    int       `json:"version"`
	ExportedAt string    `json:"exportedAt"`
	Sessions   []Session `json:"sessions"`
}

func (r *SQLiteRepo) Export(ctx context.Context, ids []string) (Export, error) {
	out := Export{Version: 1, ExportedAt: store.Now(), Sessions: []Session{}}
	if err := admin(ctx); err != nil {
		return out, err
	}
	list, err := r.List(ctx)
	if err != nil {
		return out, err
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	for _, s := range list {
		if len(ids) == 0 || wanted[s.ID] {
			if sensitiveOptions(s.Options) {
				return out, ErrInvalid
			}
			s.CredentialRef = ""
			s.HasPassword = false
			s.HasPrivateKey = false
			s.HasPassphrase = false
			s.HasProxyPassword = false
			s.HasJumpPassword = false
			out.Sessions = append(out.Sessions, s)
		}
	}
	err = r.st.Audit(ctx, store.Audit{Actor: principalID(ctx), Role: "admin", Action: "session.export"})
	return out, err
}
func principalID(ctx context.Context) string { p, _ := auth.FromContext(ctx); return p.ID }

type ImportError struct {
	Index   int    `json:"index"`
	Message string `json:"message"`
}
type ImportResult struct {
	Created      int             `json:"created"`
	Updated      int             `json:"updated"`
	Skipped      int             `json:"-"`
	SkippedItems []ImportSkipped `json:"skipped"`
	Errors       []ImportError   `json:"errors"`
}

// Import accepts configuration only, never credentials; invalid rows do not prevent valid rows.
func (r *SQLiteRepo) Import(ctx context.Context, version int, items []json.RawMessage) (ImportResult, error) {
	out := ImportResult{Errors: []ImportError{}, SkippedItems: []ImportSkipped{}}
	if err := admin(ctx); err != nil {
		return out, err
	}
	if version != 1 {
		return out, ErrInvalid
	}
	for i, raw := range items {
		var in Session
		var fields map[string]json.RawMessage
		err := parseImported(raw, &in)
		if err == nil {
			err = json.Unmarshal(raw, &fields)
		}
		if err == nil {
			for k := range fields {
				switch strings.ToLower(k) {
				case "credential", "password", "privatekey", "passphrase", "proxypassword", "jumppassword", "credentialref":
					err = ErrInvalid
				}
			}
		}
		if err == nil {
			err = prepareImported(&in)
		}
		if err != nil {
			out.Skipped++
			out.Errors = append(out.Errors, ImportError{i, "会话数据无效或包含凭证"})
			out.SkippedItems = append(out.SkippedItems, ImportSkipped{i, "会话数据无效或包含凭证"})
			continue
		}
		existing := false
		if in.ID != "" {
			_, err = r.Get(ctx, in.ID)
			if err == nil {
				existing = true
			} else if !errors.Is(err, ErrNotFound) {
				return out, err
			}
		}
		if existing {
			_, err = r.UpdateWithCredential(ctx, in.ID, Input{Session: in})
			if err == nil {
				out.Updated++
			}
		} else {
			id := in.ID
			if id == "" {
				id = store.ID()
			}
			_, err = r.create(ctx, Input{Session: in}, id)
			if err == nil {
				out.Created++
			}
		}
		if err != nil {
			return out, fmt.Errorf("import persistence: %w", err)
		}
	}
	err := r.st.Audit(ctx, store.Audit{Actor: principalID(ctx), Role: "admin", Action: "session.import", Detail: map[string]any{"created": out.Created, "updated": out.Updated, "skipped": out.Skipped}})
	return out, err
}
