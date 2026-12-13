// Password persistence keeps the hash change and its redacted audit atomic.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package store

import (
	"context"
	"database/sql"
)

func (s *Store) UserPasswordHash(ctx context.Context, id string) (string, error) {
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT password_hash FROM users WHERE id=?`, id).Scan(&hash)
	return hash, err
}

// UserPasswordCustom 报告该账号的口令是否由用户本人设置过。
// 便捷模式下首次启动会随机生成一个用户并不知道的口令，这个标记用来区分两种状态。
func (s *Store) UserPasswordCustom(ctx context.Context, id string) (bool, error) {
	var custom int
	if err := s.db.QueryRowContext(ctx, `SELECT password_custom FROM users WHERE id=?`, id).Scan(&custom); err != nil {
		return false, err
	}
	return custom == 1, nil
}

func (s *Store) UpdateUserPassword(ctx context.Context, id, oldHash, newHash string, audit Audit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE users SET password_hash=?,password_custom=1,updated_at=? WHERE id=? AND password_hash=?`, newHash, Now(), id, oldHash)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	if err = WriteAudit(ctx, tx, audit); err != nil {
		return err
	}
	return tx.Commit()
}
