// Package store owns SQLite migrations and redacted audit persistence.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Transactions must use their own executor for audit writes (the pool has one connection).
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
	"termdeck/internal/privacy"
)

type Store struct{ db *sql.DB }

func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0700); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if _, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`); err == nil {
		err = s.migrate()
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) DB() *sql.DB  { return s.db }
func (s *Store) Close() error { return s.db.Close() }

// SchemaVersion 是当前数据库结构版本（`PRAGMA user_version`）。
// 升级更新时要靠它判断「新包能否直接用在现有数据上」：包内 version.json 的 dataVersion
// 大于本值就说明该包需要先迁移结构，不能被直接应用。
const SchemaVersion = 4

func (s *Store) migrate() error {
	var version int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > SchemaVersion {
		return fmt.Errorf("unsupported database version %d", version)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
 CREATE TABLE IF NOT EXISTS users(id TEXT PRIMARY KEY,username TEXT NOT NULL UNIQUE,password_hash TEXT NOT NULL,role TEXT NOT NULL DEFAULT 'admin',agent_scoped INTEGER NOT NULL DEFAULT 0,password_custom INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS auth_sessions(token_hash TEXT PRIMARY KEY,user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,created_at TEXT NOT NULL,expires_at TEXT NOT NULL,last_seen_at TEXT NOT NULL,user_agent TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS sessions(id TEXT PRIMARY KEY,name TEXT NOT NULL,host TEXT NOT NULL,port INTEGER NOT NULL,user TEXT NOT NULL,auth_type TEXT NOT NULL,group_name TEXT NOT NULL DEFAULT '',color TEXT NOT NULL DEFAULT '',remark TEXT NOT NULL DEFAULT '',encoding TEXT NOT NULL DEFAULT 'utf-8',agent_allowed INTEGER NOT NULL DEFAULT 0,sort_order INTEGER NOT NULL DEFAULT 0,options_json TEXT NOT NULL DEFAULT '{}',credential_ref TEXT NOT NULL DEFAULT '',has_password INTEGER NOT NULL DEFAULT 0,has_private_key INTEGER NOT NULL DEFAULT 0,has_passphrase INTEGER NOT NULL DEFAULT 0,has_proxy_password INTEGER NOT NULL DEFAULT 0,has_jump_password INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,last_connected_at TEXT);
 CREATE TABLE IF NOT EXISTS vault_items(ref TEXT PRIMARY KEY,nonce BLOB NOT NULL,ciphertext BLOB NOT NULL,key_version INTEGER NOT NULL DEFAULT 1,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS known_hosts(host TEXT NOT NULL,port INTEGER NOT NULL,key_type TEXT NOT NULL,fingerprint TEXT NOT NULL,public_key BLOB NOT NULL,first_seen_at TEXT NOT NULL,PRIMARY KEY(host,port,key_type));
 CREATE TABLE IF NOT EXISTS quick_commands(id TEXT PRIMARY KEY,name TEXT NOT NULL,command TEXT NOT NULL,group_name TEXT NOT NULL DEFAULT '',sort_order INTEGER NOT NULL DEFAULT 0,created_at TEXT NOT NULL,updated_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS preferences(user_id TEXT NOT NULL,key TEXT NOT NULL,value_json TEXT NOT NULL,updated_at TEXT NOT NULL,PRIMARY KEY(user_id,key));
 CREATE TABLE IF NOT EXISTS audit_log(id INTEGER PRIMARY KEY AUTOINCREMENT,at TEXT NOT NULL,actor_id TEXT NOT NULL,actor_role TEXT NOT NULL,action TEXT NOT NULL,target TEXT NOT NULL DEFAULT '',detail_json TEXT NOT NULL DEFAULT '{}',result TEXT NOT NULL DEFAULT 'ok',remote_addr TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS idx_sessions_group ON sessions(group_name,sort_order);
 CREATE INDEX IF NOT EXISTS idx_audit_at ON audit_log(at DESC);
 CREATE INDEX IF NOT EXISTS idx_auth_expiry ON auth_sessions(expires_at);
 PRAGMA user_version=1;`)
	if err != nil {
		return err
	}
	if version < 2 {
		if _, err = tx.Exec(`ALTER TABLE sessions ADD COLUMN protocol TEXT NOT NULL DEFAULT 'ssh'`); err != nil {
			return err
		}
	}
	// v3：区分「用户自己设过口令」与「首次启动随机生成、用户并不知道的口令」，
	// 便捷模式下界面据此决定显示「设置口令」还是「修改口令」。
	// 全新库在 CREATE TABLE 里已经有这一列；老库（甚至 v1 那种只有 sessions 表的库）要补。
	hasCustom, err := columnExists(tx, "users", "password_custom")
	if err != nil {
		return err
	}
	if !hasCustom {
		if _, err = tx.Exec(`ALTER TABLE users ADD COLUMN password_custom INTEGER NOT NULL DEFAULT 0`); err != nil {
			return err
		}
	}
	if err = migrateRedactionRules(tx); err != nil {
		return err
	}
	if _, err = tx.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, SchemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}
func ID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("secure random unavailable")
	}
	return hex.EncodeToString(b)
}
func Now() string { return time.Now().UTC().Format(time.RFC3339Nano) }

type Audit struct {
	At         string `json:"at"`
	Actor      string `json:"actor"`
	Role       string `json:"-"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Result     string `json:"result"`
	Detail     any    `json:"-"`
	RemoteAddr string `json:"-"`
}
type Execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

var sensitiveAuditFieldNames = map[string]struct{}{
	"pass" + "word": {}, "passwd": {}, "pwd": {}, "passphrase": {}, "privatekey": {},
	"token": {}, "secret": {}, "authorization": {}, "cookie": {}, "setcookie": {},
	"apikey": {}, "credential": {}, "accesskey": {}, "refreshtoken": {},
	"clientsecret": {}, "idtoken": {}, "secretkey": {}, "signingkey": {}, "sessionkey": {}, "bearer": {},
}

// 字符串值扫描依赖 privacy 引擎；PII 是否启用由 Options 决定，引擎实现的 PII 规则会自动生效。
func Redact(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, v := range x {
			if sensitiveAuditField(k) {
				out[k] = "***"
			} else {
				out[k] = Redact(v)
			}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, v := range x {
			out[i] = Redact(v)
		}
		return out
	case string:
		if x == "***" || (strings.HasPrefix(x, "{{") && strings.HasSuffix(x, "}}") && strings.Index(x, "}}") == len(x)-2) {
			return x
		}
		masked, _ := privacy.Default().Mask(x)
		return masked
	}
	return v
}

func sensitiveAuditField(name string) bool {
	// Split separators and camel case so common JSON names such as privateKey
	// are recognized without matching incidental substrings such as tokenizer.
	var words []string
	start := -1
	for i, r := range name {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			if start >= 0 {
				words = append(words, strings.ToLower(name[start:i]))
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
			continue
		}
		if r >= 'A' && r <= 'Z' {
			prev := name[start:i]
			if len(prev) > 0 && ((prev[len(prev)-1] >= 'a' && prev[len(prev)-1] <= 'z') || (i+1 < len(name) && name[i+1] >= 'a' && name[i+1] <= 'z')) {
				words = append(words, strings.ToLower(prev))
				start = i
			}
		}
	}
	if start >= 0 {
		words = append(words, strings.ToLower(name[start:]))
	}
	compact := strings.Join(words, "")
	for sensitive := range sensitiveAuditFieldNames {
		if sensitive != "token" && strings.Contains(compact, sensitive) {
			return true
		}
	}
	for i, word := range words {
		if word != "token" {
			continue
		}
		if i+1 < len(words) && (words[i+1] == "count" || words[i+1] == "usage" || words[i+1] == "limit") {
			continue
		}
		return true
	}
	return false
}
func WriteAudit(ctx context.Context, e Execer, a Audit) error {
	if a.At == "" {
		a.At = Now()
	}
	if a.Result == "" {
		a.Result = "ok"
	}
	detail := []byte("{}")
	if a.Detail != nil {
		raw, err := json.Marshal(a.Detail)
		if err != nil {
			return err
		}
		var v any
		if err = json.Unmarshal(raw, &v); err != nil {
			return err
		}
		detail, err = json.Marshal(Redact(v))
		if err != nil {
			return err
		}
	}
	_, err := e.ExecContext(ctx, `INSERT INTO audit_log(at,actor_id,actor_role,action,target,detail_json,result,remote_addr) VALUES(?,?,?,?,?,?,?,?)`, a.At, a.Actor, a.Role, a.Action, a.Target, string(detail), a.Result, a.RemoteAddr)
	return err
}
func (s *Store) Audit(ctx context.Context, a Audit) error { return WriteAudit(ctx, s.db, a) }
func (s *Store) Audits(ctx context.Context, limit int) ([]Audit, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at,actor_id,action,target,result FROM audit_log ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Audit{}
	for rows.Next() {
		var a Audit
		if err = rows.Scan(&a.At, &a.Actor, &a.Action, &a.Target, &a.Result); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// columnExists 用 PRAGMA table_info 判断某表是否已有该列，避免重复 ALTER 报 duplicate column。
func columnExists(tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid     int
			name    string
			typ     string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if err = rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}
