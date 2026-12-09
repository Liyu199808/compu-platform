package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/Liyu199808/compu-platform/internal/domain"

	"modernc.org/sqlite"
)

// sqliteConstraintUnique 是 SQLITE_CONSTRAINT_UNIQUE 的扩展错误码。
// 见 modernc.org/sqlite 的 sqlite3.SQLITE_CONSTRAINT_UNIQUE。
const sqliteConstraintUnique = 2067

// CreateUserWithSession 在一个事务内创建用户与其首个会话，避免孤儿用户。
// created=false 且 err=nil 表示用户名已存在（大小写不敏感），由 service 映射为 USERNAME_TAKEN。
func (s *DB) CreateUserWithSession(ctx context.Context, u domain.User, sess domain.Session) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("开启注册事务失败：%w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// DSN 的 _txlock=immediate 让写事务从 BEGIN 起持有写锁，
	// 因此事务内的预检查不存在并发注册竞态。
	var exists int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE username = ?`, u.Username,
	).Scan(&exists); err != nil {
		return false, fmt.Errorf("检查用户名是否重复失败：%w", err)
	}
	if exists > 0 {
		return false, nil
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users(id, username, password_hash, role, email, email_notify, created_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		u.ID,
		u.Username,
		u.PasswordHash,
		string(u.Role),
		nullableAuthEmail(u.Email),
		boolToAuthInt(u.EmailNotify),
		formatAuthTime(u.CreatedAt),
	); err != nil {
		if isUniqueUsernameViolation(err) {
			return false, nil
		}
		return false, fmt.Errorf("创建用户失败：%w", err)
	}

	if err := insertSession(ctx, tx, sess); err != nil {
		return false, fmt.Errorf("创建首个会话失败：%w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("提交注册事务失败：%w", err)
	}
	return true, nil
}

// isUniqueUsernameViolation 判断 INSERT 是否撞上 users.username 唯一约束。
func isUniqueUsernameViolation(err error) bool {
	var sqliteErr *sqlite.Error
	if !errors.As(err, &sqliteErr) {
		return false
	}
	if sqliteErr.Code() == sqliteConstraintUnique {
		return true
	}
	return sqliteErr.Code()&0xff == 19 &&
		strings.Contains(sqliteErr.Error(), "UNIQUE constraint failed: users.username")
}

// UserByUsername 按用户名查询用户；username 列是 UNIQUE COLLATE NOCASE，
// 因此大小写不敏感。未找到时返回 sql.ErrNoRows。
func (s *DB) UserByUsername(ctx context.Context, username string) (domain.User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, email, email_notify, created_at
		 FROM users WHERE username = ?`,
		username,
	)
	return scanAuthUser(row)
}

// UserByID 按主键查询用户；未找到时返回 sql.ErrNoRows。
func (s *DB) UserByID(ctx context.Context, id string) (domain.User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, password_hash, role, email, email_notify, created_at
		 FROM users WHERE id = ?`,
		id,
	)
	return scanAuthUser(row)
}

// UpdateUserProfile 更新邮箱与通知偏好，并返回更新后的用户。
// 用户不存在时返回 sql.ErrNoRows。
func (s *DB) UpdateUserProfile(ctx context.Context, id string, email *string, emailNotify bool) (domain.User, error) {
	result, err := s.db.ExecContext(ctx,
		`UPDATE users SET email = ?, email_notify = ? WHERE id = ?`,
		nullableAuthEmail(email),
		boolToAuthInt(emailNotify),
		id,
	)
	if err != nil {
		return domain.User{}, fmt.Errorf("更新用户资料失败：%w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return domain.User{}, fmt.Errorf("读取更新行数失败：%w", err)
	}
	if affected == 0 {
		return domain.User{}, sql.ErrNoRows
	}
	return s.UserByID(ctx, id)
}

func scanAuthUser(row *sql.Row) (domain.User, error) {
	var (
		user         domain.User
		role         string
		email        sql.NullString
		emailNotify  int
		createdAtRaw string
	)
	if err := row.Scan(
		&user.ID,
		&user.Username,
		&user.PasswordHash,
		&role,
		&email,
		&emailNotify,
		&createdAtRaw,
	); err != nil {
		return domain.User{}, err
	}

	if email.Valid {
		value := email.String
		user.Email = &value
	}
	user.Role = domain.Role(role)
	user.EmailNotify = emailNotify != 0

	createdAt, err := parseAuthTime(createdAtRaw)
	if err != nil {
		return domain.User{}, fmt.Errorf("解析用户 created_at 失败：%w", err)
	}
	user.CreatedAt = createdAt
	return user, nil
}

// ListUsers 返回全部用户（管理员只读面板使用），按注册时间升序。
// 不查询 password_hash，避免敏感字段进入上层。
func (s *DB) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, username, role, email, email_notify, created_at
		 FROM users
		 ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, fmt.Errorf("查询用户列表失败：%w", err)
	}
	defer rows.Close()

	users := make([]domain.User, 0)
	for rows.Next() {
		var (
			user         domain.User
			role         string
			email        sql.NullString
			emailNotify  int
			createdAtRaw string
		)
		if err := rows.Scan(&user.ID, &user.Username, &role, &email, &emailNotify, &createdAtRaw); err != nil {
			return nil, fmt.Errorf("读取用户失败：%w", err)
		}
		if email.Valid {
			value := email.String
			user.Email = &value
		}
		user.Role = domain.Role(role)
		user.EmailNotify = emailNotify != 0
		createdAt, err := parseAuthTime(createdAtRaw)
		if err != nil {
			return nil, fmt.Errorf("解析用户 created_at 失败：%w", err)
		}
		user.CreatedAt = createdAt
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历用户列表失败：%w", err)
	}
	return users, nil
}

func nullableAuthEmail(email *string) any {
	if email == nil {
		return nil
	}
	return *email
}

func boolToAuthInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
