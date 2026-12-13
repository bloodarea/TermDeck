// Startup invalidation prevents persistent cookies from outliving the in-memory unlocked vault.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
// Invoke once before serving requests, never as a side effect of opening the database.
package store

import "context"

// InvalidateAllAuthSessions requires every browser to log in again after a restart.
func (s *Store) InvalidateAllAuthSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM auth_sessions`)
	return err
}
