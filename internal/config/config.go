// Package config 从环境变量加载并校验服务配置。
package config

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

// SMTPConfig 是邮件通知的可选配置；Host 为空时不发送邮件。
type SMTPConfig struct {
	Host     string
	Port     int
	TLS      string // auto / starttls / implicit / none
	Username string
	Password string
	From     string
}

// Config 是服务运行所需的全部配置。
type Config struct {
	Port            int
	DBPath          string
	Nodes           []domain.Node
	AdminInviteCode string
	CookieSecure    bool
	SessionTTL      time.Duration
	BcryptCost      int
	PublicOrigin    string
	// TrustedProxies 是允许提供 X-Forwarded-For 的反向代理网段。
	// 为空表示不信任任何代理，只使用 TCP 对端地址。
	TrustedProxies []netip.Prefix
	// LogFormat 是日志输出格式：json（默认）或 text。
	LogFormat string
	// MetricsAddr 是 Prometheus 指标监听地址；为空表示关闭。
	MetricsAddr string
	SMTP        SMTPConfig
}

// Load 从环境变量读取配置并校验；未设置的变量使用默认值。
func Load() (*Config, error) {
	port, err := intEnv("PORT", 8080)
	if err != nil {
		return nil, err
	}
	if port < 1 || port > 65535 {
		return nil, fmt.Errorf("PORT 必须在 1 到 65535 之间，当前为 %d", port)
	}

	nodes, err := parseNodes(stringEnv("GPU_NODES", "node-a:4,node-b:2"))
	if err != nil {
		return nil, err
	}

	cookieSecure, err := boolEnv("COOKIE_SECURE", false)
	if err != nil {
		return nil, err
	}

	ttl, err := durationEnv("SESSION_TTL", 168*time.Hour)
	if err != nil {
		return nil, err
	}
	if ttl <= 0 {
		return nil, fmt.Errorf("SESSION_TTL 必须大于 0，当前为 %s", ttl)
	}

	bcryptCost, err := intEnv("BCRYPT_COST", 12)
	if err != nil {
		return nil, err
	}
	if bcryptCost < 4 || bcryptCost > 31 {
		return nil, fmt.Errorf("BCRYPT_COST 必须在 4 到 31 之间，当前为 %d", bcryptCost)
	}

	smtpPort, err := intEnv("SMTP_PORT", 587)
	if err != nil {
		return nil, err
	}
	if smtpPort < 1 || smtpPort > 65535 {
		return nil, fmt.Errorf("SMTP_PORT 必须在 1 到 65535 之间，当前为 %d", smtpPort)
	}

	smtpTLS, err := smtpTLSEnv("SMTP_TLS", "auto")
	if err != nil {
		return nil, err
	}

	trustedProxies, err := parseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return nil, err
	}

	logFormat, err := logFormatEnv("LOG_FORMAT", "json")
	if err != nil {
		return nil, err
	}

	return &Config{
		Port:            port,
		DBPath:          stringEnv("DB_PATH", "data/platform.db"),
		Nodes:           nodes,
		AdminInviteCode: os.Getenv("ADMIN_INVITE_CODE"),
		CookieSecure:    cookieSecure,
		SessionTTL:      ttl,
		BcryptCost:      bcryptCost,
		PublicOrigin:    os.Getenv("PUBLIC_ORIGIN"),
		TrustedProxies:  trustedProxies,
		LogFormat:       logFormat,
		MetricsAddr:     strings.TrimSpace(os.Getenv("METRICS_ADDR")),
		SMTP: SMTPConfig{
			Host:     os.Getenv("SMTP_HOST"),
			Port:     smtpPort,
			TLS:      smtpTLS,
			Username: os.Getenv("SMTP_USERNAME"),
			Password: os.Getenv("SMTP_PASSWORD"),
			From:     os.Getenv("SMTP_FROM"),
		},
	}, nil
}

// logFormatEnv 读取并校验 LOG_FORMAT；空值使用默认 json。
func logFormatEnv(key, fallback string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if raw == "" {
		return fallback, nil
	}
	switch raw {
	case "json", "text":
		return raw, nil
	}
	return "", fmt.Errorf("%s 必须是 json 或 text，当前为 %q", key, raw)
}

// smtpTLSEnv 读取并校验 SMTP_TLS；空值使用 auto。
func smtpTLSEnv(key, fallback string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if raw == "" {
		return fallback, nil
	}
	switch raw {
	case "auto", "starttls", "implicit", "none":
		return raw, nil
	}
	return "", fmt.Errorf("%s 必须是 auto/starttls/implicit/none，当前为 %q", key, raw)
}

// stringEnv 读取字符串环境变量；空值视为未设置并返回默认值。
func stringEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// intEnv 读取整数环境变量。
func intEnv(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s 必须是整数，当前为 %q", key, raw)
	}
	return v, nil
}

// boolEnv 读取布尔环境变量。
func boolEnv(key string, fallback bool) (bool, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, fmt.Errorf("%s 必须是布尔值，当前为 %q", key, raw)
	}
	return v, nil
}

// durationEnv 读取 Go duration 格式的环境变量。
func durationEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	v, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s 必须是合法时长（如 168h），当前为 %q", key, raw)
	}
	return v, nil
}

// parseTrustedProxies 解析逗号分隔的 CIDR；也接受不带掩码的单个 IP（按 /32 或 /128 处理）。
func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	parts := strings.Split(raw, ",")
	prefixes := make([]netip.Prefix, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			return nil, fmt.Errorf("TRUSTED_PROXIES 中存在空项：%q", raw)
		}

		if prefix, err := netip.ParsePrefix(item); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}

		addr, err := netip.ParseAddr(item)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES 项必须是 CIDR 或 IP，当前为 %q", item)
		}
		prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return prefixes, nil
}

// parseNodes 解析形如 "node-a:4,node-b:2" 的节点配置。
func parseNodes(raw string) ([]domain.Node, error) {
	parts := strings.Split(raw, ",")
	nodes := make([]domain.Node, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))

	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			return nil, fmt.Errorf("GPU_NODES 中存在空项：%q", raw)
		}

		name, countRaw, ok := strings.Cut(item, ":")
		name = strings.TrimSpace(name)
		countRaw = strings.TrimSpace(countRaw)
		if !ok || name == "" || countRaw == "" {
			return nil, fmt.Errorf("GPU_NODES 项格式应为 name:count，当前为 %q", item)
		}
		if _, exists := seen[name]; exists {
			return nil, fmt.Errorf("GPU_NODES 中节点名重复：%q", name)
		}

		count, err := strconv.Atoi(countRaw)
		if err != nil {
			return nil, fmt.Errorf("节点 %q 的 GPU 数量必须是整数，当前为 %q", name, countRaw)
		}
		if count < 0 {
			return nil, fmt.Errorf("节点 %q 的 GPU 数量不能为负数，当前为 %d", name, count)
		}

		seen[name] = struct{}{}
		nodes = append(nodes, domain.Node{Name: name, TotalGPUs: count})
	}

	if len(nodes) == 0 {
		return nil, fmt.Errorf("GPU_NODES 不能为空")
	}
	return nodes, nil
}
