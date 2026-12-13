// Group operations aggregate existing sessions and move rows atomically with their audit.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// The virtual default group includes legacy empty group names and is always listed.
package session

import (
	"context"
	"errors"
	"sort"
	"strings"
	"termdeck/internal/store"
	"unicode"
	"unicode/utf8"
)

const DefaultGroup = "默认"

var ErrConflict = errors.New("session: conflict")

type Group struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func groupName(s string) string {
	if s == "" {
		return DefaultGroup
	}
	return s
}
func validGroup(s string) bool {
	return strings.TrimSpace(s) == s && s != "" && utf8.RuneCountInString(s) <= 128 && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (r *SQLiteRepo) Groups(ctx context.Context) ([]Group, error) {
	list, err := r.List(ctx)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{DefaultGroup: 0}
	for _, s := range list {
		counts[groupName(s.Group)]++
	}
	out := make([]Group, 0, len(counts))
	for name, n := range counts {
		out = append(out, Group{name, n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}
func (r *SQLiteRepo) MoveGroup(ctx context.Context, from, to string, rename bool) error {
	if err := admin(ctx); err != nil {
		return err
	}
	if !validGroup(from) || !validGroup(to) || from == to {
		return ErrInvalid
	}
	tx, err := r.st.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE group_name=? OR (?=? AND group_name='')`, from, from, DefaultGroup).Scan(&n); err != nil {
		return err
	}
	if n == 0 && from != DefaultGroup {
		return ErrNotFound
	}
	if rename {
		if to == DefaultGroup {
			return ErrConflict
		}
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sessions WHERE group_name=?`, to).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrConflict
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE sessions SET group_name=?,updated_at=? WHERE group_name=? OR (?=? AND group_name='')`, to, store.Now(), from, from, DefaultGroup)
	if err != nil {
		return err
	}
	action := "group.delete"
	if rename {
		action = "group.rename"
	}
	if err = audit(ctx, tx, action, ""); err != nil {
		return err
	}
	return tx.Commit()
}
