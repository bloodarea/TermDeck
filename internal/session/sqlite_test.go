// SQLite session tests exercise durable CRUD, credentials, scope and portable configuration.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/store"
	"termdeck/internal/vault"
	"testing"
)

func ptr(s string) *string { return &s }
func TestSQLiteRepoLifecycle(t *testing.T) {
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{ID: "test", Role: "admin"})
	dir := t.TempDir()
	path := filepath.Join(dir, "termdeck.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	v := vault.New(filepath.Join(dir, "vault.key"))
	if err = v.Initialize("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	if err = v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	r := NewSQLiteRepo(st, v)
	a := valid()
	a.Group = "G"
	a.SortOrder = 3
	a.Options = map[string]any{"proxy": map[string]any{"type": "socks5", "host": "127.0.0.1", "port": 1080}, "fontSize": 14.0}
	a, err = r.CreateWithCredential(ctx, Input{Session: a, Credential: &Credential{Password: ptr("tdfx7Km2Q"), PrivateKey: ptr("tdfx7Km2Q"), Passphrase: ptr("tdfx7Km2Q"), ProxyPassword: ptr("tdfx7Km2Q"), JumpPassword: ptr("tdfx7Km2Q")}})
	if err != nil {
		t.Fatal(err)
	}
	if !a.HasPassword || !a.HasPrivateKey || !a.HasPassphrase || !a.HasProxyPassword || !a.HasJumpPassword || a.CredentialRef == "" {
		t.Fatal("missing metadata")
	}
	c, err := r.Credentials(ctx, a.ID)
	if err != nil || *c.Password != "tdfx7Km2Q" || *c.ProxyPassword != "tdfx7Km2Q" || *c.JumpPassword != "tdfx7Km2Q" {
		t.Fatal("credential read", err)
	}
	var encrypted []byte
	if err = st.DB().QueryRow(`SELECT ciphertext FROM vault_items WHERE ref=?`, a.CredentialRef).Scan(&encrypted); err != nil || strings.Contains(string(encrypted), "tdfx7Km2Q") {
		t.Fatal("unencrypted credential", err)
	}
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), "tdfx7Km2Q") || strings.Contains(string(raw), "vault://") {
		t.Fatal("secret leaked")
	}
	b := valid()
	b.Name = "beta"
	b.Group = "G"
	b.SortOrder = 0
	b, err = r.Create(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := r.List(ctx)
	if err != nil || len(rows) != 2 || rows[0].ID != b.ID {
		t.Fatal("sort", rows, err)
	}
	g := "G"
	rows, err = r.ListFiltered(ctx, Filter{Query: "root", Group: &g})
	if err != nil || len(rows) != 2 {
		t.Fatal("search", err)
	}
	rows, _ = r.ListFiltered(ctx, Filter{Query: "beta"})
	if len(rows) != 1 || rows[0].ID != b.ID {
		t.Fatal("name search")
	}
	absent := "absent"
	rows, _ = r.ListFiltered(ctx, Filter{Group: &absent})
	if len(rows) != 0 {
		t.Fatal("group filter")
	}
	reordered, err := r.Reorder(ctx, "G", []string{a.ID, b.ID})
	if err != nil || reordered[0].ID != a.ID {
		t.Fatal("reorder", err)
	}
	if _, err = r.Reorder(ctx, "G", []string{a.ID, a.ID}); !errors.Is(err, ErrInvalid) {
		t.Fatal("duplicate accepted", err)
	}
	if _, err = r.Reorder(ctx, "other", []string{a.ID}); !errors.Is(err, ErrInvalid) {
		t.Fatal("cross group reorder")
	}
	clone, err := r.Clone(ctx, a.ID, "")
	if err != nil || clone.HasPassword || clone.HasPrivateKey || clone.HasPassphrase || clone.HasProxyPassword || clone.HasJumpPassword || clone.CredentialRef != "" {
		t.Fatal("clone copied credentials", err)
	}
	v.Lock()
	a.Name = "changed"
	if err = r.Update(ctx, a); err != nil {
		t.Fatal("configuration update should work while locked", err)
	}
	got, err := r.Get(ctx, a.ID)
	if err != nil || !got.HasPassword || got.Options["fontSize"] != 14.0 {
		t.Fatal("metadata retention", err)
	}
	if _, err = r.UpdateWithCredential(ctx, a.ID, Input{Session: a, Credential: &Credential{Password: ptr("")}}); !errors.Is(err, vault.ErrLocked) {
		t.Fatal("locked write", err)
	}
	if _, err = r.Credentials(ctx, a.ID); !errors.Is(err, vault.ErrLocked) {
		t.Fatal("locked read", err)
	}
	if err = v.Unlock("tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	got, err = r.UpdateWithCredential(ctx, a.ID, Input{Session: a, Credential: &Credential{Password: ptr("")}})
	if err != nil || got.HasPassword || !got.HasPrivateKey || !got.HasPassphrase || !got.HasProxyPassword || !got.HasJumpPassword {
		t.Fatal("partial secret clear", err)
	}
	got, err = r.Patch(ctx, a.ID, Patch{Name: ptr("patched"), Color: ptr("#123456")})
	if err != nil || got.Name != "patched" {
		t.Fatal(err)
	}
	agent := auth.WithPrincipal(context.Background(), auth.Principal{ID: "agent", Role: "agent"})
	if _, err = r.Get(agent, a.ID); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("agent read bypass")
	}
	if err = r.Delete(agent, a.ID); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("agent delete bypass")
	}
	if _, err = r.Clone(agent, a.ID, ""); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("agent clone bypass")
	}
	if _, err = r.Reorder(agent, "G", []string{a.ID}); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("agent reorder bypass")
	}
	if _, err = r.Export(agent, nil); !errors.Is(err, auth.ErrForbidden) {
		t.Fatal("agent export bypass")
	}
	exp, err := r.Export(ctx, nil)
	if err != nil || exp.Version != 1 || len(exp.Sessions) != 3 {
		t.Fatal("export", err)
	}
	raw, _ = json.Marshal(exp)
	if strings.Contains(string(raw), "tdfx7Km2Q") || strings.Contains(string(raw), "credentialRef") || strings.Contains(string(raw), `"credential"`) {
		t.Fatal("export leaked")
	}
	item, _ := json.Marshal(exp.Sessions[0])
	result, err := r.Import(ctx, 1, []json.RawMessage{item, json.RawMessage(`{"name":"invalid"}`), json.RawMessage(`{"credential":{"password":"tdfx7Km2Q"}}`)})
	if err != nil || result.Updated != 1 || result.Skipped != 2 || len(result.Errors) != 2 {
		t.Fatalf("import %+v %v", result, err)
	}
	newItem := valid()
	newItem.ID = "portable-import-id"
	newRaw, _ := json.Marshal(newItem)
	result, err = r.Import(ctx, 1, []json.RawMessage{newRaw})
	if err != nil || result.Created != 1 {
		t.Fatalf("new import %+v %v", result, err)
	}
	result, err = r.Import(ctx, 1, []json.RawMessage{newRaw})
	if err != nil || result.Updated != 1 || result.Created != 0 {
		t.Fatalf("stable import identity %+v %v", result, err)
	}
	if _, err = r.Import(ctx, 2, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal("version accepted")
	}
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r = NewSQLiteRepo(st, v)
	got, err = r.Get(ctx, a.ID)
	if err != nil || got.Name != "patched" || !got.HasPrivateKey {
		t.Fatal("restart", got, err)
	}
	if err = r.Delete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = r.Get(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	var n int
	_ = st.DB().QueryRow(`SELECT count(*) FROM vault_items WHERE ref=?`, a.CredentialRef).Scan(&n)
	if n != 0 {
		t.Fatal("orphan secret")
	}
	entries, err := st.Audits(ctx, 100)
	if err != nil || len(entries) < 8 {
		t.Fatal("audit missing", err)
	}
}
