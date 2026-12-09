package store_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/testutil"
)

func TestDeleteExpiredSessions(t *testing.T) {
	db := testutil.NewTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

	user := domain.User{
		ID:           "u-expired",
		Username:     "alice",
		PasswordHash: "hash",
		Role:         domain.RoleUser,
		CreatedAt:    now.Add(-3 * time.Hour),
	}
	expired := domain.Session{
		TokenHash:  "expired-token",
		UserID:     user.ID,
		CreatedAt:  now.Add(-2 * time.Hour),
		ExpiresAt:  now.Add(-time.Hour),
		LastSeenAt: now.Add(-2 * time.Hour),
	}
	created, err := db.CreateUserWithSession(ctx, user, expired)
	if err != nil {
		t.Fatalf("创建用户与会话失败：%v", err)
	}
	if !created {
		t.Fatal("创建用户应返回 created=true")
	}

	valid := domain.Session{
		TokenHash:  "valid-token",
		UserID:     user.ID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Hour),
		LastSeenAt: now,
	}
	if err := db.CreateSession(ctx, valid); err != nil {
		t.Fatalf("创建有效会话失败：%v", err)
	}

	deleted, err := db.DeleteExpiredSessions(ctx, now)
	if err != nil {
		t.Fatalf("清理过期会话失败：%v", err)
	}
	if deleted != 1 {
		t.Fatalf("删除行数错误：got=%d want=1", deleted)
	}

	if _, err := db.SessionByTokenHash(ctx, expired.TokenHash); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("过期会话应被删除，实际 err=%v", err)
	}
	if _, err := db.SessionByTokenHash(ctx, valid.TokenHash); err != nil {
		t.Fatalf("有效会话不应被删除：%v", err)
	}
}

func TestDeleteExpiredSessionsOnClosedDB(t *testing.T) {
	db := testutil.NewTestStore(t)
	if err := db.Close(); err != nil {
		t.Fatalf("关闭数据库失败：%v", err)
	}

	if _, err := db.DeleteExpiredSessions(context.Background(), time.Now()); err == nil {
		t.Fatal("关闭数据库后清理应返回错误")
	}
}
