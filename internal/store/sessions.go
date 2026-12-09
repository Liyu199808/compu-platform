package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

// authExecer 同时由 *sql.DB 与 *sql.Tx 满足，供会话 INSERT 复用。
type authExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// CreateSession 写入一个会话；TokenHash 必须是 token 的 SHA-256 十六进制。
func (s *DB) CreateSession(ctx context.Context, sess domain.Session) error {
	if err := insertSession(ctx, s.db, sess); err != nil {
		return fmt.Errorf("创建会话失败：%w", err)
	}
	return nil
}

// insertSession 是 CreateSession 与注册事务共用的单条 INSERT。
func insertSession(ctx context.Context, ex authExecer, sess domain.Session) error {
	_, err := ex.ExecContext(ctx,
		`INSERT INTO sessions(token_hash, user_id, created_at, expires_at, last_seen_at)
		 VALUES(?, ?, ?, ?, ?)`,
		sess.TokenHash,
		sess.UserID,
		formatAuthTime(sess.CreatedAt),
		formatAuthTime(sess.ExpiresAt),
		formatAuthTime(sess.LastSeenAt),
	)
	return err
}

// SessionByTokenHash 按 token 哈希查询会话；不存在时返回 sql.ErrNoRows。
func (s *DB) SessionByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error) {
	var (
		sess                       domain.Session
		createdAt, expiresAt, seen string
	)
	err := s.db.QueryRowContext(ctx,
		`SELECT token_hash, user_id, created_at, expires_at, last_seen_at
		 FROM sessions WHERE token_hash = ?`,
		tokenHash,
	).Scan(&sess.TokenHash, &sess.UserID, &createdAt, &expiresAt, &seen)
	if err != nil {
		return domain.Session{}, err
	}

	if sess.CreatedAt, err = parseAuthTime(createdAt); err != nil {
		return domain.Session{}, fmt.Errorf("解析会话 created_at 失败：%w", err)
	}
	if sess.ExpiresAt, err = parseAuthTime(expiresAt); err != nil {
		return domain.Session{}, fmt.Errorf("解析会话 expires_at 失败：%w", err)
	}
	if sess.LastSeenAt, err = parseAuthTime(seen); err != nil {
		return domain.Session{}, fmt.Errorf("解析会话 last_seen_at 失败：%w", err)
	}
	return sess, nil
}

// DeleteExpiredSessions 删除 expires_at 早于 now 的会话，返回删除行数。
// 时间是统一格式的 UTC RFC3339 文本，字典序比较与时间序一致。
func (s *DB) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE expires_at < ?`, formatAuthTime(now),
	)
	if err != nil {
		return 0, fmt.Errorf("清理过期会话失败：%w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("读取清理会话影响行数失败：%w", err)
	}
	return affected, nil
}

// DeleteSession 删除会话；删除 0 行不算错误，保证登出幂等。
func (s *DB) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM sessions WHERE token_hash = ?`, tokenHash,
	); err != nil {
		return fmt.Errorf("删除会话失败：%w", err)
	}
	return nil
}

// formatAuthTime 把时间统一写成 UTC RFC3339（秒精度）。
func formatAuthTime(t time.Time) string {
	return t.UTC().Truncate(time.Second).Format(time.RFC3339)
}

// parseAuthTime 解析 store 中统一存放的 UTC RFC3339 时间。
func parseAuthTime(raw string) (time.Time, error) {
	return time.Parse(time.RFC3339, raw)
}
