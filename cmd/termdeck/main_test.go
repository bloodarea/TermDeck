// Startup tests cover one-time admin initialization without persistent real credentials.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package main

import (
	"os"
	"path/filepath"
	"strings"
	"termdeck/internal/auth"
	"termdeck/internal/store"
	"termdeck/internal/vault"
	"testing"
)

func TestInitializeAdmin(t *testing.T) {
	t.Setenv("TERMDECK_ADMIN_USER", "admin")
	t.Setenv("TERMDECK_ADMIN_PASSWORD", "tdfx7Km2Q")
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v := vault.New(filepath.Join(dir, "vault.key"))
	a := auth.New(st, v)
	if err = initializeAdmin(a, v, dir); err != nil {
		t.Fatal(err)
	}
	if _, err = a.Login("admin", "tdfx7Km2Q"); err != nil {
		t.Fatal(err)
	}
	if !v.IsUnlocked() {
		t.Fatal("key wrapping failed")
	}
	if err = initializeAdmin(a, v, dir); err != nil {
		t.Fatal("second init", err)
	}
	n, err := a.CountUsers()
	if err != nil || n != 1 {
		t.Fatal("duplicate admin")
	}
	if _, err = os.Stat(filepath.Join(dir, "initial-admin.txt")); !os.IsNotExist(err) {
		t.Fatal("environment password must not be persisted")
	}
}
func TestGeneratedAdminPassword(t *testing.T) {
	t.Setenv("TERMDECK_ADMIN_USER", "")
	t.Setenv("TERMDECK_ADMIN_PASSWORD", "")
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v := vault.New(filepath.Join(dir, "vault.key"))
	a := auth.New(st, v)
	// Capture direct console output to avoid printing even generated test credentials in evidence.
	original := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	err = initializeAdmin(a, v, dir)
	os.Stdout = original
	_ = writer.Close()
	_ = reader.Close()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "initial-admin.txt"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	if len(lines) < 2 {
		t.Fatal("missing password file")
	}
	password := strings.TrimPrefix(lines[1], "password: ")
	if len(password) != 20 {
		t.Fatal("password length must be 20")
	}
	if _, err = a.Login("admin", password); err != nil {
		t.Fatal("generated admin cannot login")
	}
}

// TestNextListenAddrs 覆盖端口顺延策略：用户没显式指定端口时才允许改用相邻端口。
func TestNextListenAddrs(t *testing.T) {
	// 用户显式指定端口：只试这一个，绝不悄悄换端口
	got := nextListenAddrs("127.0.0.1:49467", false)
	if len(got) != 1 || got[0] != "127.0.0.1:49467" {
		t.Fatalf("explicit listen must not fall back, got %v", got)
	}
	// 默认端口：首选原地址，随后顺延 9 个
	got = nextListenAddrs("127.0.0.1:49467", true)
	if len(got) != 10 {
		t.Fatalf("expect 10 candidates, got %d", len(got))
	}
	if got[0] != "127.0.0.1:49467" || got[1] != "127.0.0.1:49468" || got[9] != "127.0.0.1:49476" {
		t.Fatalf("unexpected candidate order: %v", got)
	}
	// 非法地址不解包，原样返回，由调用方报错
	got = nextListenAddrs("not-an-address", true)
	if len(got) != 1 || got[0] != "not-an-address" {
		t.Fatalf("invalid listen must be returned as-is, got %v", got)
	}
}
