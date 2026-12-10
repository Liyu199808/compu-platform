package service_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/service"
	"github.com/Liyu199808/compu-platform/internal/store"
	"github.com/Liyu199808/compu-platform/internal/testutil"

	"golang.org/x/crypto/bcrypt"
)

var authTestNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func newAuthTestService(t *testing.T, mutate func(*config.Config)) (*service.AuthService, *store.DB, *clock.FakeClock) {
	t.Helper()

	db := testutil.NewTestStore(t)
	cfg := &config.Config{BcryptCost: 4, SessionTTL: time.Hour}
	if mutate != nil {
		mutate(cfg)
	}
	clk := clock.NewFakeClock(authTestNow)
	return service.NewAuthService(db, cfg, clk), db, clk
}

func authTestMustRegister(t *testing.T, svc *service.AuthService, username string) *service.AuthResult {
	t.Helper()

	result, err := svc.Register(context.Background(), service.RegisterInput{
		Username: username,
		Password: "password123",
	})
	if err != nil {
		t.Fatalf("注册 %q 失败：%v", username, err)
	}
	return result
}

type authenticateStub struct {
	*store.DB
	session domain.Session
	sessErr error
	userErr error
}

func (s *authenticateStub) SessionByTokenHash(context.Context, string) (domain.Session, error) {
	return s.session, s.sessErr
}

func (s *authenticateStub) UserByID(context.Context, string) (domain.User, error) {
	return domain.User{}, s.userErr
}

func TestAuthenticateFailureBranches(t *testing.T) {
	db := testutil.NewTestStore(t)
	cfg := &config.Config{BcryptCost: 4, SessionTTL: time.Hour}
	clk := clock.NewFakeClock(authTestNow)

	cases := []struct {
		name    string
		session domain.Session
		sessErr error
		userErr error
		code    string
	}{
		{
			name:    "会话过期",
			session: domain.Session{UserID: "u1", ExpiresAt: authTestNow.Add(-time.Minute)},
			code:    "UNAUTHORIZED",
		},
		{
			name:    "用户不存在",
			session: domain.Session{UserID: "u1", ExpiresAt: authTestNow.Add(time.Hour)},
			userErr: sql.ErrNoRows,
			code:    "UNAUTHORIZED",
		},
		{
			name:    "会话查询失败",
			sessErr: errors.New("boom"),
			code:    "INTERNAL",
		},
		{
			name:    "用户查询失败",
			session: domain.Session{UserID: "u1", ExpiresAt: authTestNow.Add(time.Hour)},
			userErr: errors.New("boom"),
			code:    "INTERNAL",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stub := &authenticateStub{DB: db, session: tc.session, sessErr: tc.sessErr, userErr: tc.userErr}
			svc := service.NewAuthService(stub, cfg, clk)
			_, err := svc.Authenticate(context.Background(), "token")
			if err == nil {
				t.Fatal("应返回错误")
			}
			authTestRequireDomainError(t, err, tc.code, map[string]int{"UNAUTHORIZED": 401, "INTERNAL": 500}[tc.code])
		})
	}
}

func authTestRequireDomainError(t *testing.T, err error, code string, status int) {
	t.Helper()

	var domainErr *domain.Error
	if !errors.As(err, &domainErr) {
		t.Fatalf("期望 *domain.Error，实际为：%v", err)
	}
	if domainErr.Code != code || domainErr.HTTPStatus != status {
		t.Fatalf("错误码不符：got=%s/%d, want=%s/%d",
			domainErr.Code, domainErr.HTTPStatus, code, status)
	}
}

func authTestMedian(t *testing.T, n int, fn func()) time.Duration {
	t.Helper()

	samples := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		fn()
		samples = append(samples, time.Since(start))
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	return samples[len(samples)/2]
}

func TestAuthRegisterSuccess(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	result := authTestMustRegister(t, svc, "alice")

	if result.User.Role != domain.RoleUser {
		t.Fatalf("新用户角色应为 USER，实际为 %s", result.User.Role)
	}
	if result.Token == "" {
		t.Fatal("注册应自动登录并返回会话 token")
	}
	if result.User.PasswordHash == "password123" ||
		!strings.HasPrefix(result.User.PasswordHash, "$2") {
		t.Fatalf("密码必须以 bcrypt 哈希存储，实际为 %q", result.User.PasswordHash)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(result.User.PasswordHash), []byte("password123")); err != nil {
		t.Fatalf("bcrypt 哈希无法校验原密码：%v", err)
	}
}

func TestAuthRegisterDuplicateUsernameCaseInsensitive(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	authTestMustRegister(t, svc, "Alice")

	_, err := svc.Register(context.Background(), service.RegisterInput{
		Username: "alice",
		Password: "password123",
	})
	authTestRequireDomainError(t, err, "USERNAME_TAKEN", 409)
}

func TestAuthRegisterInvalidUsername(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	cases := []string{"ab", "alice!", strings.Repeat("a", 33)}

	for _, username := range cases {
		_, err := svc.Register(context.Background(), service.RegisterInput{
			Username: username,
			Password: "password123",
		})
		authTestRequireDomainError(t, err, "INVALID_NAME", 400)
	}
}

func TestAuthRegisterWeakPassword(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	cases := map[string]string{
		"too_short": "short12",
		"too_long":  strings.Repeat("a", 73),
	}

	for name, password := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Register(context.Background(), service.RegisterInput{
				Username: "alice",
				Password: password,
			})
			authTestRequireDomainError(t, err, "INVALID_PASSWORD", 400)
		})
	}
}

func TestAuthRegisterInvalidEmail(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	email := "not-an-email"

	_, err := svc.Register(context.Background(), service.RegisterInput{
		Username: "alice",
		Password: "password123",
		Email:    &email,
	})
	authTestRequireDomainError(t, err, "INVALID_EMAIL", 400)
}

func TestAuthRegisterWrongInviteCode(t *testing.T) {
	svc, _, _ := newAuthTestService(t, func(cfg *config.Config) {
		cfg.AdminInviteCode = "correct-code"
	})

	_, err := svc.Register(context.Background(), service.RegisterInput{
		Username:        "alice",
		Password:        "password123",
		AdminInviteCode: "wrong-code",
	})
	authTestRequireDomainError(t, err, "INVALID_INVITE_CODE", 400)
}

func TestAuthRegisterValidInviteCodeAdmin(t *testing.T) {
	svc, _, _ := newAuthTestService(t, func(cfg *config.Config) {
		cfg.AdminInviteCode = "correct-code"
	})

	result, err := svc.Register(context.Background(), service.RegisterInput{
		Username:        "alice",
		Password:        "password123",
		AdminInviteCode: "correct-code",
	})
	if err != nil {
		t.Fatalf("带正确邀请码注册失败：%v", err)
	}
	if result.User.Role != domain.RoleAdmin {
		t.Fatalf("正确邀请码应创建 ADMIN，实际为 %s", result.User.Role)
	}
}

func TestAuthRegisterInviteCodeUnsetStaysUser(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)

	result, err := svc.Register(context.Background(), service.RegisterInput{
		Username:        "alice",
		Password:        "password123",
		AdminInviteCode: "anything",
	})
	if err != nil {
		t.Fatalf("未配置邀请码时注册失败：%v", err)
	}
	if result.User.Role != domain.RoleUser {
		t.Fatalf("未配置邀请码时任何注册都应是 USER，实际为 %s", result.User.Role)
	}
}

func TestAuthLoginSuccess(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	registered := authTestMustRegister(t, svc, "alice")

	loggedIn, err := svc.Login(context.Background(), "alice", "password123")
	if err != nil {
		t.Fatalf("登录失败：%v", err)
	}
	if loggedIn.User.ID != registered.User.ID {
		t.Fatalf("登录用户 ID 不符：got=%s want=%s", loggedIn.User.ID, registered.User.ID)
	}
	if loggedIn.Token == "" || loggedIn.Token == registered.Token {
		t.Fatalf("登录应创建新的 session token，got=%q", loggedIn.Token)
	}

	user, err := svc.Authenticate(context.Background(), loggedIn.Token)
	if err != nil {
		t.Fatalf("登录 token 无法通过会话校验：%v", err)
	}
	if user.ID != registered.User.ID {
		t.Fatalf("会话校验返回的用户不符：got=%s want=%s", user.ID, registered.User.ID)
	}
}

func TestAuthLoginWrongPassword(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	authTestMustRegister(t, svc, "alice")

	_, err := svc.Login(context.Background(), "alice", "wrong-password")
	authTestRequireDomainError(t, err, "INVALID_CREDENTIALS", 401)
}

func TestAuthLoginUnknownUser(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)

	_, err := svc.Login(context.Background(), "nobody", "password123")
	authTestRequireDomainError(t, err, "INVALID_CREDENTIALS", 401)
}

// TestAuthLoginTimingParity 验证用户不存在时仍执行了 bcrypt 比对：
// 未知用户登录的中位耗时不应明显低于一次同 cost 的 bcrypt 比对。
func TestAuthLoginTimingParity(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	authTestMustRegister(t, svc, "alice")

	ctx := context.Background()
	// 预热，避免首次调用的初始化噪声。
	_, _ = svc.Login(ctx, "nobody", "password123")

	unknownUser := authTestMedian(t, 7, func() {
		_, _ = svc.Login(ctx, "nobody", "password123")
	})

	hash, err := bcrypt.GenerateFromPassword([]byte("password123"), 4)
	if err != nil {
		t.Fatalf("生成 bcrypt 基线失败：%v", err)
	}
	baseline := authTestMedian(t, 7, func() {
		_ = bcrypt.CompareHashAndPassword(hash, []byte("password123"))
	})

	if unknownUser < baseline/2 {
		t.Fatalf("未知用户登录耗时 %s 明显低于 bcrypt 基线 %s，疑似未执行 dummy 比对",
			unknownUser, baseline)
	}
}

func TestSessionTokenStoredHashed(t *testing.T) {
	svc, db, _ := newAuthTestService(t, nil)
	result := authTestMustRegister(t, svc, "alice")

	var stored string
	if err := db.SQLDB().QueryRow(
		`SELECT token_hash FROM sessions WHERE user_id = ?`, result.User.ID,
	).Scan(&stored); err != nil {
		t.Fatalf("查询会话失败：%v", err)
	}

	sum := sha256.Sum256([]byte(result.Token))
	want := hex.EncodeToString(sum[:])
	if stored != want {
		t.Fatalf("DB 中应为 token 的 SHA-256：got=%s want=%s", stored, want)
	}
	if stored == result.Token {
		t.Fatal("DB 不应保存 token 原文")
	}
}

func TestSessionExpiryAbsolute(t *testing.T) {
	svc, _, clk := newAuthTestService(t, nil)
	result := authTestMustRegister(t, svc, "alice")

	clk.Advance(time.Hour - time.Second)
	if _, err := svc.Authenticate(context.Background(), result.Token); err != nil {
		t.Fatalf("过期前 1 秒会话应仍有效：%v", err)
	}

	clk.Advance(time.Second)
	_, err := svc.Authenticate(context.Background(), result.Token)
	authTestRequireDomainError(t, err, "UNAUTHORIZED", 401)
}

func TestSessionAuthenticateUnknownToken(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)

	_, err := svc.Authenticate(context.Background(), "not-a-real-token")
	authTestRequireDomainError(t, err, "UNAUTHORIZED", 401)
}

func TestAuthLogoutDeletesSession(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	result := authTestMustRegister(t, svc, "alice")

	if err := svc.Logout(context.Background(), result.Token); err != nil {
		t.Fatalf("登出失败：%v", err)
	}
	_, err := svc.Authenticate(context.Background(), result.Token)
	authTestRequireDomainError(t, err, "UNAUTHORIZED", 401)

	// 重复登出应幂等。
	if err := svc.Logout(context.Background(), result.Token); err != nil {
		t.Fatalf("重复登出应幂等，实际失败：%v", err)
	}
}

func TestAuthUpdateProfileEmail(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	result := authTestMustRegister(t, svc, "alice")

	email := "alice@example.com"
	updated, err := svc.UpdateProfile(context.Background(), result.User.ID, service.ProfilePatch{
		EmailSet: true,
		Email:    &email,
	})
	if err != nil {
		t.Fatalf("更新邮箱失败：%v", err)
	}
	if updated.Email == nil || *updated.Email != email {
		t.Fatalf("邮箱未更新：got=%v want=%s", updated.Email, email)
	}

	bad := "nope"
	_, err = svc.UpdateProfile(context.Background(), result.User.ID, service.ProfilePatch{
		EmailSet: true,
		Email:    &bad,
	})
	authTestRequireDomainError(t, err, "INVALID_EMAIL", 400)
}

func TestAuthUpdateProfileClearEmail(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	email := "alice@example.com"
	result, err := svc.Register(context.Background(), service.RegisterInput{
		Username: "alice",
		Password: "password123",
		Email:    &email,
	})
	if err != nil {
		t.Fatalf("注册失败：%v", err)
	}

	updated, err := svc.UpdateProfile(context.Background(), result.User.ID, service.ProfilePatch{
		EmailSet: true,
		Email:    nil,
	})
	if err != nil {
		t.Fatalf("清除邮箱失败：%v", err)
	}
	if updated.Email != nil {
		t.Fatalf("邮箱应被清除，实际为 %q", *updated.Email)
	}
}

func TestAuthUpdateProfileEmailNotify(t *testing.T) {
	svc, _, _ := newAuthTestService(t, nil)
	result := authTestMustRegister(t, svc, "alice")

	enabled := true
	updated, err := svc.UpdateProfile(context.Background(), result.User.ID, service.ProfilePatch{
		EmailNotify: &enabled,
	})
	if err != nil {
		t.Fatalf("更新 email_notify 失败：%v", err)
	}
	if !updated.EmailNotify {
		t.Fatal("email_notify 应为 true")
	}

	// 未提供 email_notify 时应保持原值。
	unchanged, err := svc.UpdateProfile(context.Background(), result.User.ID, service.ProfilePatch{})
	if err != nil {
		t.Fatalf("空 patch 更新失败：%v", err)
	}
	if !unchanged.EmailNotify {
		t.Fatal("空 patch 不应改变 email_notify")
	}
}
