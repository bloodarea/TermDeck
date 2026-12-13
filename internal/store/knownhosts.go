// Known-host persistence requires explicit acceptance and commits its audit atomically.
// 注意事项：遵循 AGENTS.md > skills/ > 文件头注释。
package store

import (
	"context"
	"errors"
)

var ErrHostKeyConflict = errors.New("known host already exists")

type KnownHost struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	KeyType     string `json:"keyType"`
	Fingerprint string `json:"fingerprint"`
	PublicKey   []byte `json:"-"`
}

func (s *Store) KnownHosts(ctx context.Context, host string, port int) ([]KnownHost, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT host,port,key_type,fingerprint,public_key FROM known_hosts WHERE host=? AND port=? ORDER BY key_type`, host, port)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KnownHost{}
	for rows.Next() {
		var k KnownHost
		if err = rows.Scan(&k.Host, &k.Port, &k.KeyType, &k.Fingerprint, &k.PublicKey); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) SaveKnownHost(ctx context.Context, k KnownHost, replace bool, a Audit) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM known_hosts WHERE host=? AND port=?`, k.Host, k.Port).Scan(&n); err != nil {
		return err
	}
	if n > 0 && !replace {
		return ErrHostKeyConflict
	}
	if replace {
		if _, err = tx.ExecContext(ctx, `DELETE FROM known_hosts WHERE host=? AND port=?`, k.Host, k.Port); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO known_hosts(host,port,key_type,fingerprint,public_key,first_seen_at) VALUES(?,?,?,?,?,?)`, k.Host, k.Port, k.KeyType, k.Fingerprint, k.PublicKey, Now()); err != nil {
		return err
	}
	a.Detail = k
	if err = WriteAudit(ctx, tx, a); err != nil {
		return err
	}
	return tx.Commit()
}
