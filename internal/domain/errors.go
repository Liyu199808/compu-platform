package domain

import "fmt"

// Error 是平台统一的业务错误，携带 HTTP 状态码与稳定错误码。
type Error struct {
	Code       string
	Message    string
	HTTPStatus int
}

// Error 实现 error 接口。
func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// NewError 构造一个业务错误。
func NewError(status int, code, msg string) *Error {
	return &Error{Code: code, Message: msg, HTTPStatus: status}
}

// 预置错误码，对应 DESIGN §7.4；动态文案场景可用 NewError 覆盖 Message。
var (
	ErrInvalidJSON        = NewError(400, "INVALID_JSON", "请求体不是合法 JSON")
	ErrInvalidName        = NewError(400, "INVALID_NAME", "任务名称不合法")
	ErrInvalidGPUCount    = NewError(400, "INVALID_GPU_COUNT", "GPU 数量不合法")
	ErrInvalidDuration    = NewError(400, "INVALID_DURATION", "运行时长不合法")
	ErrInvalidEmail       = NewError(400, "INVALID_EMAIL", "邮箱格式不合法")
	ErrInvalidInviteCode  = NewError(400, "INVALID_INVITE_CODE", "管理员邀请码错误")
	ErrUnauthorized       = NewError(401, "UNAUTHORIZED", "未登录或会话已过期")
	ErrInvalidCredentials = NewError(401, "INVALID_CREDENTIALS", "用户名或密码错误")
	ErrInvalidOrigin      = NewError(403, "INVALID_ORIGIN", "请求来源校验失败")
	ErrTaskNotFound       = NewError(404, "TASK_NOT_FOUND", "任务不存在")
	ErrUsernameTaken      = NewError(409, "USERNAME_TAKEN", "用户名已被占用")
	ErrInvalidTransition  = NewError(409, "INVALID_TRANSITION", "当前状态不允许该操作")
	// 提交幂等键：格式非法 400；同一 key 对应不同请求 409。
	ErrInvalidQuery          = NewError(400, "INVALID_QUERY", "查询参数不合法")
	ErrInvalidIdempotencyKey = NewError(400, "INVALID_IDEMPOTENCY_KEY", "Idempotency-Key 不合法")
	ErrIdempotencyKeyReused  = NewError(409, "IDEMPOTENCY_KEY_REUSED", "同一幂等键对应了不同的请求")
	ErrPayloadTooLarge       = NewError(413, "PAYLOAD_TOO_LARGE", "请求体超过大小限制")
	ErrRateLimited           = NewError(429, "RATE_LIMITED", "请求过于频繁")
	ErrTooManyConnections    = NewError(429, "TOO_MANY_CONNECTIONS", "实时连接数过多，请关闭其他页面后重试")
	ErrInternal              = NewError(500, "INTERNAL", "服务器内部错误")
)
