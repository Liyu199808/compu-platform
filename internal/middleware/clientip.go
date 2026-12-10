package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// maxForwardedForHops 限制单次解析的 X-Forwarded-For 条目数，避免超长头放大 CPU。
const maxForwardedForHops = 16

// ClientIP 返回用于限流的客户端地址。
//
// 默认只信任 TCP 对端地址；仅当对端命中 trusted 网段时，才从
// X-Forwarded-For 右向左取第一个非受信地址。这样代理追加的真实客户端地址有效，
// 客户端伪造在左侧的值无效。若所有条目都受信，返回最左侧合法地址；
// 没有任何合法条目时回退到对端地址。
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	remoteText := remoteHost(r.RemoteAddr)
	remote, err := netip.ParseAddr(remoteText)
	if err != nil {
		return r.RemoteAddr
	}
	if !trustedAddr(remote, trusted) {
		return remote.String()
	}

	parts := forwardedForParts(r.Header.Get("X-Forwarded-For"))
	var leftmost netip.Addr
	for i := len(parts) - 1; i >= 0; i-- {
		addr, ok := parseForwardedAddr(parts[i])
		if !ok {
			continue
		}
		leftmost = addr
		if !trustedAddr(addr, trusted) {
			return addr.String()
		}
	}
	if leftmost.IsValid() {
		return leftmost.String()
	}
	return remote.String()
}

func remoteHost(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

func trustedAddr(addr netip.Addr, trusted []netip.Prefix) bool {
	for _, prefix := range trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// forwardedForParts 只保留最右侧 maxForwardedForHops 项；越靠左的值越可能被伪造。
func forwardedForParts(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) > maxForwardedForHops {
		parts = parts[len(parts)-maxForwardedForHops:]
	}
	return parts
}

func parseForwardedAddr(raw string) (netip.Addr, bool) {
	value := strings.TrimSpace(raw)
	value = strings.TrimPrefix(value, "[")
	value = strings.TrimSuffix(value, "]")
	if value == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}
