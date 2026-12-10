package config_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/config"
)

// envKeys 是 Config 读取的全部环境变量；测试前统一清空，避免受外部环境影响。
var envKeys = []string{
	"PORT",
	"DB_PATH",
	"GPU_NODES",
	"ADMIN_INVITE_CODE",
	"COOKIE_SECURE",
	"SESSION_TTL",
	"BCRYPT_COST",
	"PUBLIC_ORIGIN",
	"TRUSTED_PROXIES",
	"LOG_FORMAT",
	"METRICS_ADDR",
	"SMTP_HOST",
	"SMTP_PORT",
	"SMTP_TLS",
	"SMTP_USERNAME",
	"SMTP_PASSWORD",
	"SMTP_FROM",
}

func resetEnv(t *testing.T) {
	t.Helper()
	for _, key := range envKeys {
		t.Setenv(key, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	resetEnv(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() 返回错误：%v", err)
	}

	if cfg.Port != 8080 {
		t.Fatalf("PORT 默认值错误：got=%d, want=8080", cfg.Port)
	}
	if cfg.DBPath != "data/platform.db" {
		t.Fatalf("DB_PATH 默认值错误：got=%q", cfg.DBPath)
	}
	if len(cfg.Nodes) != 2 {
		t.Fatalf("节点数量错误：got=%d, want=2", len(cfg.Nodes))
	}
	if cfg.Nodes[0].Name != "node-a" || cfg.Nodes[0].TotalGPUs != 4 {
		t.Fatalf("node-a 配置错误：%+v", cfg.Nodes[0])
	}
	if cfg.Nodes[1].Name != "node-b" || cfg.Nodes[1].TotalGPUs != 2 {
		t.Fatalf("node-b 配置错误：%+v", cfg.Nodes[1])
	}
	if cfg.SessionTTL != 168*time.Hour {
		t.Fatalf("SESSION_TTL 默认值错误：got=%s", cfg.SessionTTL)
	}
	if cfg.BcryptCost != 12 {
		t.Fatalf("BCRYPT_COST 默认值错误：got=%d", cfg.BcryptCost)
	}
	if cfg.CookieSecure {
		t.Fatal("COOKIE_SECURE 默认值应为 false")
	}
	if cfg.SMTP.Port != 587 {
		t.Fatalf("SMTP_PORT 默认值错误：got=%d", cfg.SMTP.Port)
	}
	if cfg.SMTP.TLS != "auto" {
		t.Fatalf("SMTP_TLS 默认值错误：got=%q", cfg.SMTP.TLS)
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Fatalf("TRUSTED_PROXIES 默认值应为空：%v", cfg.TrustedProxies)
	}
	if cfg.LogFormat != "json" {
		t.Fatalf("LOG_FORMAT 默认值错误：got=%q", cfg.LogFormat)
	}
	if cfg.MetricsAddr != "" {
		t.Fatalf("METRICS_ADDR 默认值应为空：%q", cfg.MetricsAddr)
	}
}

func TestLoadParsesTrustedProxies(t *testing.T) {
	resetEnv(t)
	t.Setenv("TRUSTED_PROXIES", "127.0.0.1/32, ::1, 10.0.0.0/8")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() 返回错误：%v", err)
	}
	if len(cfg.TrustedProxies) != 3 {
		t.Fatalf("TRUSTED_PROXIES 数量错误：got=%d", len(cfg.TrustedProxies))
	}
	if !cfg.TrustedProxies[0].Contains(netip.MustParseAddr("127.0.0.1")) {
		t.Fatalf("未解析出 127.0.0.1/32：%v", cfg.TrustedProxies[0])
	}
	if !cfg.TrustedProxies[1].Contains(netip.MustParseAddr("::1")) {
		t.Fatalf("未把单个 IP 解析为 /128：%v", cfg.TrustedProxies[1])
	}
	if !cfg.TrustedProxies[2].Contains(netip.MustParseAddr("10.1.2.3")) {
		t.Fatalf("未解析出 10.0.0.0/8：%v", cfg.TrustedProxies[2])
	}
}

func TestLoadRejectsInvalidTrustedProxies(t *testing.T) {
	cases := []string{
		"not-a-cidr",
		"127.0.0.1/33",
		"127.0.0.1,,::1",
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			resetEnv(t)
			t.Setenv("TRUSTED_PROXIES", raw)
			if _, err := config.Load(); err == nil {
				t.Fatalf("TRUSTED_PROXIES=%q 预期报错，实际成功", raw)
			}
		})
	}
}

func TestLoadRejectsInvalidSMTPTLS(t *testing.T) {
	resetEnv(t)
	t.Setenv("SMTP_TLS", "ssl")

	if _, err := config.Load(); err == nil {
		t.Fatal("非法 SMTP_TLS 应返回错误")
	}
}

func TestLoadParsesGPUNodes(t *testing.T) {
	resetEnv(t)
	t.Setenv("GPU_NODES", "node-a:8, node-b:0")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() 返回错误：%v", err)
	}
	if len(cfg.Nodes) != 2 {
		t.Fatalf("节点数量错误：got=%d, want=2", len(cfg.Nodes))
	}
	if cfg.Nodes[0].Name != "node-a" || cfg.Nodes[0].TotalGPUs != 8 {
		t.Fatalf("node-a 配置错误：%+v", cfg.Nodes[0])
	}
	if cfg.Nodes[1].Name != "node-b" || cfg.Nodes[1].TotalGPUs != 0 {
		t.Fatalf("node-b 配置错误：%+v", cfg.Nodes[1])
	}
}

func TestLoadRejectsInvalidNodes(t *testing.T) {
	cases := []string{
		"node-a",
		"node-a:x",
		"node-a:-1",
		"node-a:1,node-a:2",
		"node-a:1,,node-b:2",
		":2",
		"node-a:1:2",
	}
	for _, raw := range cases {
		t.Run(raw, func(t *testing.T) {
			resetEnv(t)
			t.Setenv("GPU_NODES", raw)
			if _, err := config.Load(); err == nil {
				t.Fatalf("GPU_NODES=%q 预期报错，实际成功", raw)
			}
		})
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		key   string
		value string
	}{
		{"PORT", "0"},
		{"PORT", "70000"},
		{"PORT", "abc"},
		{"SESSION_TTL", "0s"},
		{"SESSION_TTL", "abc"},
		{"BCRYPT_COST", "3"},
		{"BCRYPT_COST", "32"},
		{"COOKIE_SECURE", "maybe"},
		{"LOG_FORMAT", "xml"},
		{"SMTP_PORT", "0"},
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			resetEnv(t)
			t.Setenv(tc.key, tc.value)
			if _, err := config.Load(); err == nil {
				t.Fatalf("%s=%q 预期报错，实际成功", tc.key, tc.value)
			}
		})
	}
}

func TestLoadOptionalValues(t *testing.T) {
	resetEnv(t)
	t.Setenv("ADMIN_INVITE_CODE", "secret")
	t.Setenv("PUBLIC_ORIGIN", "https://example.com")
	t.Setenv("COOKIE_SECURE", "true")
	t.Setenv("LOG_FORMAT", "text")
	t.Setenv("METRICS_ADDR", "127.0.0.1:9090")
	t.Setenv("SMTP_HOST", "log")
	t.Setenv("SMTP_PORT", "2525")
	t.Setenv("SMTP_USERNAME", "mailer")
	t.Setenv("SMTP_PASSWORD", "pass")
	t.Setenv("SMTP_FROM", "noreply@example.com")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load() 返回错误：%v", err)
	}
	if cfg.AdminInviteCode != "secret" {
		t.Fatalf("ADMIN_INVITE_CODE 错误：%q", cfg.AdminInviteCode)
	}
	if cfg.PublicOrigin != "https://example.com" {
		t.Fatalf("PUBLIC_ORIGIN 错误：%q", cfg.PublicOrigin)
	}
	if !cfg.CookieSecure {
		t.Fatal("COOKIE_SECURE 应为 true")
	}
	if cfg.LogFormat != "text" {
		t.Fatalf("LOG_FORMAT 错误：%q", cfg.LogFormat)
	}
	if cfg.MetricsAddr != "127.0.0.1:9090" {
		t.Fatalf("METRICS_ADDR 错误：%q", cfg.MetricsAddr)
	}
	if cfg.SMTP.Host != "log" || cfg.SMTP.Port != 2525 {
		t.Fatalf("SMTP 配置错误：%+v", cfg.SMTP)
	}
	if cfg.SMTP.Username != "mailer" || cfg.SMTP.Password != "pass" || cfg.SMTP.From != "noreply@example.com" {
		t.Fatalf("SMTP 凭据配置错误：%+v", cfg.SMTP)
	}
}
