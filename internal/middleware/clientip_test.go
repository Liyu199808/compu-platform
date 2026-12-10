package middleware_test

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/Liyu199808/compu-platform/internal/middleware"
)

func mustPrefixes(t *testing.T, values ...string) []netip.Prefix {
	t.Helper()
	out := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		out = append(out, netip.MustParsePrefix(value))
	}
	return out
}

func TestClientIP(t *testing.T) {
	cases := []struct {
		name     string
		remote   string
		forward  string
		trusted  []string
		expected string
	}{
		{
			name:     "无代理时忽略 XFF",
			remote:   "203.0.113.5:1234",
			forward:  "1.1.1.1",
			expected: "203.0.113.5",
		},
		{
			name:     "受信代理取最右未受信地址",
			remote:   "10.0.0.2:1234",
			forward:  "1.1.1.1, 203.0.113.5",
			trusted:  []string{"10.0.0.0/8"},
			expected: "203.0.113.5",
		},
		{
			name:     "跳过多个受信代理",
			remote:   "10.0.0.2:1234",
			forward:  "1.1.1.1, 203.0.113.5, 172.16.0.3",
			trusted:  []string{"10.0.0.0/8", "172.16.0.0/12"},
			expected: "203.0.113.5",
		},
		{
			name:     "伪造的左侧值不生效",
			remote:   "10.0.0.2:1234",
			forward:  "9.9.9.9, 203.0.113.5",
			trusted:  []string{"10.0.0.0/8"},
			expected: "203.0.113.5",
		},
		{
			name:     "全部受信时取最左合法值",
			remote:   "10.0.0.2:1234",
			forward:  "10.0.0.3, 10.0.0.4",
			trusted:  []string{"10.0.0.0/8"},
			expected: "10.0.0.3",
		},
		{
			name:     "非法条目回退对端地址",
			remote:   "10.0.0.2:1234",
			forward:  "unknown, ,",
			trusted:  []string{"10.0.0.0/8"},
			expected: "10.0.0.2",
		},
		{
			name:     "IPv6 代理与客户端",
			remote:   "[::1]:1234",
			forward:  "2001:db8::1",
			trusted:  []string{"::1/128"},
			expected: "2001:db8::1",
		},
		{
			name:     "带方括号的转发地址",
			remote:   "[::1]:1234",
			forward:  "[2001:db8::2]",
			trusted:  []string{"::1/128"},
			expected: "2001:db8::2",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/", nil)
			req.RemoteAddr = tc.remote
			if tc.forward != "" {
				req.Header.Set("X-Forwarded-For", tc.forward)
			}
			got := middleware.ClientIP(req, mustPrefixes(t, tc.trusted...))
			if got != tc.expected {
				t.Fatalf("ClientIP() = %q, want %q", got, tc.expected)
			}
		})
	}
}
