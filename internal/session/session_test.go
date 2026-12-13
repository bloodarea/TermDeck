package session

import (
	"context"
	"errors"
	"testing"
)

func valid() Session {
	return Session{Name: "prod", Host: "10.0.0.1", Port: 22, User: "root", AuthType: AuthPassword}
}

func TestValidate(t *testing.T) {
	if err := valid().Validate(); err != nil {
		t.Fatalf("合法会话不应报错：%v", err)
	}
	cases := []Session{
		{Name: "", Host: "h", Port: 22, User: "u", AuthType: AuthPassword},
		{Name: "n", Host: "", Port: 22, User: "u", AuthType: AuthPassword},
		{Name: "n", Host: "h", Port: 22, User: "", AuthType: AuthPassword},
		{Name: "n", Host: "h", Port: 0, User: "u", AuthType: AuthPassword},
		{Name: "n", Host: "h", Port: 70000, User: "u", AuthType: AuthPassword},
		{Name: "n", Host: "h", Port: 22, User: "u", AuthType: "telnet"},
	}
	for i, c := range cases {
		if err := c.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("用例 %d 期望 ErrInvalid，实际 %v", i, err)
		}
	}
}

func TestSensitiveOptions(t *testing.T) {
	for _, key := range []string{"password", "ProxyPassword", "passwd", "passphrase", "privateKey", "accessToken", "clientSecret"} {
		s := valid()
		s.Options = map[string]any{"nested": []any{map[string]any{key: "tdfx7Km2Q"}}}
		if !errors.Is(s.Validate(), ErrInvalid) {
			t.Fatalf("secret key %s accepted", key)
		}
	}
}

func TestMemoryRepoCRUD(t *testing.T) {
	ctx := context.Background()
	r := NewMemoryRepo()

	created, err := r.Create(ctx, valid())
	if err != nil {
		t.Fatalf("创建失败：%v", err)
	}
	if created.ID == "" {
		t.Fatal("创建后必须回填 ID")
	}

	list, _ := r.List(ctx)
	if len(list) != 1 {
		t.Fatalf("期望 1 条，实际 %d", len(list))
	}

	created.Name = "prod-2"
	if err := r.Update(ctx, created); err != nil {
		t.Fatalf("更新失败：%v", err)
	}
	got, _ := r.Get(ctx, created.ID)
	if got.Name != "prod-2" {
		t.Fatalf("更新未生效：%q", got.Name)
	}

	if err := r.Delete(ctx, created.ID); err != nil {
		t.Fatalf("删除失败：%v", err)
	}
	if _, err := r.Get(ctx, created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("删除后应返回 ErrNotFound，实际 %v", err)
	}
	if err := r.Update(ctx, created); !errors.Is(err, ErrNotFound) {
		t.Fatalf("更新不存在的会话应返回 ErrNotFound，实际 %v", err)
	}
}
