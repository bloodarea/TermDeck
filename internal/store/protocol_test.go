// Protocol migration tests upgrade a genuine version-one sessions table without rewriting rows.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestVersionOneProtocolMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, e := sql.Open("sqlite", path)
	if e != nil {
		t.Fatal(e)
	}
	_, e = db.Exec(`CREATE TABLE sessions(id TEXT PRIMARY KEY,name TEXT NOT NULL,host TEXT NOT NULL,port INTEGER NOT NULL,user TEXT NOT NULL,auth_type TEXT NOT NULL,group_name TEXT NOT NULL DEFAULT '',sort_order INTEGER NOT NULL DEFAULT 0);INSERT INTO sessions(id,name,host,port,user,auth_type) VALUES('old','old','host',22,'user','password');PRAGMA user_version=1;`)
	if e != nil {
		t.Fatal(e)
	}
	_ = db.Close()
	st, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	var protocol string
	if e = st.DB().QueryRow(`SELECT protocol FROM sessions WHERE id='old'`).Scan(&protocol); e != nil || protocol != "ssh" {
		t.Fatal(protocol, e)
	}
}
