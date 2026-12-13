// Quick command persistence tests verify warning-only handling of saved text.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package quickcmd

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"termdeck/internal/auth"
	"termdeck/internal/store"
)

func TestSaveWarningsPreserveCommand(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := auth.WithPrincipal(context.Background(), auth.Principal{ID: "test", Role: "admin"})
	r := New(st)
	token := "gh" + "p_" + "FAKE" + strings.Repeat("A", 32)
	text := "echo " + token + " " + token + "\nAPI_KEY=" + "fake-key-value\n"
	for _, id := range []string{"", "update"} {
		if id != "" {
			items, e := r.List(ctx)
			if e != nil || len(items) != 1 {
				t.Fatal("saved command unavailable")
			}
			id = items[0].ID
		}
		got, e := r.Save(ctx, id, Input{Name: "warning test", Command: text})
		if e != nil {
			t.Fatal("save must not block sensitive configuration")
		}
		if got.Command != text || len(got.Warnings) != 2 {
			t.Fatal("save changed source or omitted warning categories")
		}
		for _, warning := range got.Warnings {
			if warning.Field != "command" || warning.Count != 1 && warning.Count != 2 {
				t.Fatal("invalid warning summary")
			}
		}
		items, e := r.List(ctx)
		if e != nil || len(items) != 1 || items[0].Command != text {
			t.Fatal("stored command does not match submitted bytes")
		}
		var raw string
		if e = st.DB().QueryRow(`SELECT detail_json FROM audit_log WHERE target=? ORDER BY id DESC LIMIT 1`, got.ID).Scan(&raw); e != nil {
			t.Fatal("save audit missing")
		}
		if strings.Contains(raw, "FAKE") || strings.Contains(raw, "fake-key-value") || !strings.Contains(raw, `"count":2`) {
			t.Fatal("audit is not a count-only summary")
		}
	}
	clean, err := r.Save(ctx, "", Input{Name: "clean", Command: "echo hello"})
	if err != nil || len(clean.Warnings) != 0 {
		t.Fatal("clean save should not have warnings")
	}
}
