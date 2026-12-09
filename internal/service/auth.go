// Package service 承载业务规则：认证、权限判断与事务编排。
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/clock"
	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// ErrInvalidPassword 是 DESIGN §7.4 之外新增的密码校验错误码（已与用户确认）。
var ErrInvalidPassword = domain.NewError(400, "INVALID_PASSWORD", "密码长度必须为 8 到 72 字节")

// errInvalidUsername 复用已有 INVALID_NAME 码，但使用注册场景的文案。
var errInvalidUsername = domain.NewError(400, "INVALID_NAME", "用户名必须为 3–32 位字母、数字或下划线")

var authUsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,32}$`)

const (
	authDefaultSessionTTL = 168 * time.Hour
	authSessionTokenBytes = 32
	authDummyPassword     = "compu-platform-dummy-password"
)

// Store 是认证服务所需的最小数据访问契约（接口隔离，T2/T4 各自定义自己的窄接口）。
type Store interface {
	CreateUserWithSession(ctx context.Context, u domain.User, sess domain.Session) (bool, error)
	UserByUsername(ctx context.Context, username string) (domain.User, error)
	UserByID(ctx context.Context, id string) (domain.User, error)
	ListUsers(ctx context.Context) ([]domain.User, error)
	UpdateUserProfile(ctx context.Context, id string, email *string, emailNotify bool) (domain.User, error)
	CreateSession(ctx context.Context, sess domain.Session) error
	SessionByTokenHash(ctx context.Context, tokenHash string) (domain.Session, error)
	DeleteSession(ctx context.Context, tokenHash string) error
}

// RegisterInput 是注册请求的业务输入。
type RegisterInput struct {
	Username        string
	Password        string
	Email           *string
	AdminInviteCode string
}

// ProfilePatch 描述一次资料更新；EmailSet=false 表示未修改邮箱。
type ProfilePatch struct {
	EmailSet    bool
	Email       *string
	EmailNotify *bool
}

// AuthResult 是注册/登录结果；Token 只用于下发 cookie，绝不入库。
type AuthResult struct {
	User  *domain.User
	Token string
}

// AuthService 实现注册、登录、登出、会话校验与资料更新。
type AuthService struct {
	store           Store
	clk             clock.Clock
	bcryptCost      int
	sessionTTL      time.Duration
	adminInviteCode string
	dummyHash       []byte
}

// NewAuthService 构造认证服务；对空配置做防御性归一化，供测试与默认启动使用。
func NewAuthService(store Store, cfg *config.Config, clk clock.Clock) *AuthService {
	if clk == nil {
		clk = clock.NewRealClock()
	}

	cost := bcrypt.DefaultCost
	ttl := authDefaultSessionTTL
	invite := ""
	if cfg != nil {
		if cfg.BcryptCost >= bcrypt.MinCost && cfg.BcryptCost <= bcrypt.MaxCost {
			cost = cfg.BcryptCost
		}
		if cfg.SessionTTL > 0 {
			ttl = cfg.SessionTTL
		}
		invite = cfg.AdminInviteCode
	}

	// 预生成 dummy hash，使“用户不存在”与“密码错误”都执行一次同 cost 的 bcrypt。
	dummy, err := bcrypt.GenerateFromPassword([]byte(authDummyPassword), cost)
	if err != nil {
		dummy, _ = bcrypt.GenerateFromPassword([]byte(authDummyPassword), bcrypt.DefaultCost)
	}

	return &AuthService{
		store:           store,
		clk:             clk,
		bcryptCost:      cost,
		sessionTTL:      ttl,
		adminInviteCode: invite,
		dummyHash:       dummy,
	}
}

// SessionTTL 返回归一化后的会话有效期，供 cookie Max-Age 使用。
func (s *AuthService) SessionTTL() time.Duration {
	return s.sessionTTL
}

// Register 校验输入、创建用户并自动建立首个会话。
func (s *AuthService) Register(ctx context.Context, in RegisterInput) (*AuthResult, error) {
	if !authUsernamePattern.MatchString(in.Username) {
		return nil, errInvalidUsername
	}
	if err := authValidatePassword(in.Password); err != nil {
		return nil, err
	}
	email, err := authNormalizeEmail(in.Email)
	if err != nil {
		return nil, err
	}
	role, err := authResolveRole(s.adminInviteCode, in.AdminInviteCode)
	if err != nil {
		return nil, err
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), s.bcryptCost)
	if err != nil {
		return nil, domain.ErrInternal
	}

	now := s.clk.Now().UTC().Truncate(time.Second)
	user := domain.User{
		ID:           uuid.NewString(),
		Username:     in.Username,
		PasswordHash: string(hash),
		Role:         role,
		Email:        email,
		EmailNotify:  false,
		CreatedAt:    now,
	}

	token, sess, err := s.newSession(user.ID, now)
	if err != nil {
		return nil, err
	}
	created, err := s.store.CreateUserWithSession(ctx, user, sess)
	if err != nil {
		return nil, domain.ErrInternal
	}
	if !created {
		return nil, domain.ErrUsernameTaken
	}
	return &AuthResult{User: &user, Token: token}, nil
}

// Login 校验凭证并建立新会话；用户不存在时也执行一次 bcrypt，防时序探测。
func (s *AuthService) Login(ctx context.Context, username, password string) (*AuthResult, error) {
	user, err := s.store.UserByUsername(ctx, username)
	if errors.Is(err, sql.ErrNoRows) {
		_ = bcrypt.CompareHashAndPassword(s.dummyHash, []byte(password))
		return nil, domain.ErrInvalidCredentials
	}
	if err != nil {
		return nil, domain.ErrInternal
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, domain.ErrInvalidCredentials
	}

	now := s.clk.Now().UTC().Truncate(time.Second)
	token, sess, err := s.newSession(user.ID, now)
	if err != nil {
		return nil, err
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return nil, domain.ErrInternal
	}
	return &AuthResult{User: &user, Token: token}, nil
}

// Logout 删除当前 token 对应的会话；空 token 或已删除都视为成功。
func (s *AuthService) Logout(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	if err := s.store.DeleteSession(ctx, hashAuthToken(rawToken)); err != nil {
		return domain.ErrInternal
	}
	return nil
}

// Authenticate 把原始 token 解析为当前用户，供 RequireAuth 使用。
func (s *AuthService) Authenticate(ctx context.Context, rawToken string) (*domain.User, error) {
	if rawToken == "" {
		return nil, domain.ErrUnauthorized
	}

	sess, err := s.store.SessionByTokenHash(ctx, hashAuthToken(rawToken))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrUnauthorized
	}
	if err != nil {
		return nil, domain.ErrInternal
	}
	if !s.clk.Now().UTC().Before(sess.ExpiresAt) {
		return nil, domain.ErrUnauthorized
	}

	user, err := s.store.UserByID(ctx, sess.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrUnauthorized
	}
	if err != nil {
		return nil, domain.ErrInternal
	}
	return &user, nil
}

// UpdateProfile 更新邮箱与通知偏好；未提供的字段保持不变。
func (s *AuthService) UpdateProfile(ctx context.Context, userID string, patch ProfilePatch) (*domain.User, error) {
	user, err := s.store.UserByID(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrUnauthorized
	}
	if err != nil {
		return nil, domain.ErrInternal
	}

	if patch.EmailSet {
		email, err := authNormalizeEmail(patch.Email)
		if err != nil {
			return nil, err
		}
		user.Email = email
	}
	if patch.EmailNotify != nil {
		user.EmailNotify = *patch.EmailNotify
	}

	updated, err := s.store.UpdateUserProfile(ctx, user.ID, user.Email, user.EmailNotify)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrUnauthorized
	}
	if err != nil {
		return nil, domain.ErrInternal
	}
	return &updated, nil
}

// ListUsers 返回全部用户，仅供管理员只读面板使用；路由层用 RequireAdmin 保护。
func (s *AuthService) ListUsers(ctx context.Context) ([]domain.User, error) {
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return nil, domain.ErrInternal
	}
	return users, nil
}

// newSession 生成 32 字节随机 token 与对应会话；DB 只保存 token 的 SHA-256。
func (s *AuthService) newSession(userID string, now time.Time) (string, domain.Session, error) {
	raw := make([]byte, authSessionTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", domain.Session{}, domain.ErrInternal
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	created := now.UTC().Truncate(time.Second)
	sess := domain.Session{
		TokenHash:  hashAuthToken(token),
		UserID:     userID,
		CreatedAt:  created,
		ExpiresAt:  created.Add(s.sessionTTL),
		LastSeenAt: created,
	}
	return token, sess, nil
}

func hashAuthToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

func authValidatePassword(password string) error {
	// bcrypt 只接受 8–72 字节；按字节而不是 rune 计数。
	if len(password) < 8 || len(password) > 72 {
		return ErrInvalidPassword
	}
	return nil
}

// authNormalizeEmail 把 nil/空白视为“不设置”，否则做基本格式校验。
func authNormalizeEmail(raw *string) (*string, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil, nil
	}
	if !authIsEmail(value) {
		return nil, domain.ErrInvalidEmail
	}
	return &value, nil
}

func authIsEmail(value string) bool {
	addr, err := mail.ParseAddress(value)
	if err != nil || addr.Address != value {
		return false
	}
	at := strings.LastIndex(value, "@")
	if at <= 0 || at == len(value)-1 {
		return false
	}
	return strings.Contains(value[at+1:], ".")
}

// authResolveRole 处理管理员邀请码：env 未配置时一律 USER。
func authResolveRole(configured, provided string) (domain.Role, error) {
	if configured == "" || provided == "" {
		return domain.RoleUser, nil
	}
	if subtle.ConstantTimeCompare([]byte(provided), []byte(configured)) != 1 {
		return "", domain.ErrInvalidInviteCode
	}
	return domain.RoleAdmin, nil
}
