package notifier

import (
	"context"
	"crypto/tls"
	"fmt"
	"log"
	"net"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/Liyu199808/compu-platform/internal/config"
)

// SMTPMailer 是标准库 net/smtp 的邮件发送实现。
//
// 行为：
//   - SMTP_HOST 为空：直接跳过（未配置邮件）；
//   - SMTP_HOST=log：把邮件写入日志（测试与演示用）；
//   - 其他：正常 SMTP 发送，未配置 SMTP_FROM 时跳过。
type SMTPMailer struct {
	cfg       config.SMTPConfig
	logger    *log.Logger
	tlsConfig *tls.Config // 测试可注入自签名证书的信任配置
}

// NewSMTPMailer 构造邮件发送器；logger 为 nil 时使用标准日志。
func NewSMTPMailer(cfg config.SMTPConfig, logger *log.Logger) *SMTPMailer {
	if logger == nil {
		logger = log.Default()
	}
	return &SMTPMailer{cfg: cfg, logger: logger}
}

// Send 发送一封纯文本邮件。
func (m *SMTPMailer) Send(ctx context.Context, to, subject, body string) error {
	rawHost := strings.TrimSpace(m.cfg.Host)
	switch strings.ToLower(rawHost) {
	case "":
		return nil
	case "log":
		m.logger.Printf("[mail] to=%s subject=%s\n%s", to, subject, body)
		return nil
	}

	from := strings.TrimSpace(m.cfg.From)
	if from == "" {
		m.logger.Printf("跳过完成通知邮件：SMTP_FROM 未配置 to=%s", to)
		return nil
	}

	mode := m.effectiveTLS()
	addr := net.JoinHostPort(rawHost, strconv.Itoa(m.cfg.Port))
	tlsConfig := m.tlsConfig
	if tlsConfig == nil {
		tlsConfig = &tls.Config{ServerName: rawHost, MinVersion: tls.VersionTLS12}
	}
	dialer := &net.Dialer{Timeout: emailTimeout}

	var conn net.Conn
	var err error
	if mode == "implicit" {
		conn, err = tls.DialWithDialer(dialer, "tcp", addr, tlsConfig)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return fmt.Errorf("连接 SMTP 失败：%w", err)
	}

	// 建连超时之外，认证与发送同样需要上限，否则可能无限挂起。
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(emailTimeout))
	}

	client, err := smtp.NewClient(conn, rawHost)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("创建 SMTP 客户端失败：%w", err)
	}
	defer func() { _ = client.Close() }()

	if mode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return fmt.Errorf("SMTP 服务器不支持 STARTTLS")
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("SMTP STARTTLS 失败：%w", err)
		}
	}

	if m.cfg.Username != "" {
		// 隐式 TLS 下 smtp.Client 没有公开字段标记 TLS，标准 PlainAuth 会
		// 误判为明文；这里使用仅用于“已确认 TLS 连接”的 PLAIN 实现。
		var auth smtp.Auth
		if mode == "implicit" {
			auth = &implicitPlainAuth{username: m.cfg.Username, password: m.cfg.Password, host: rawHost}
		} else {
			auth = smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, rawHost)
		}
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 认证失败：%w", err)
		}
	}
	if err := client.Mail(from); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败：%w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("SMTP RCPT TO 失败：%w", err)
	}

	writer, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败：%w", err)
	}
	if _, err := writer.Write(buildMessage(from, to, subject, body)); err != nil {
		_ = writer.Close()
		return fmt.Errorf("写入邮件内容失败：%w", err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("提交邮件内容失败：%w", err)
	}
	if err := client.Quit(); err != nil {
		return fmt.Errorf("SMTP QUIT 失败：%w", err)
	}
	return nil
}

// effectiveTLS 把配置归一为 implicit/starttls/none。
// auto 时：465 视为隐式 TLS，其他端口要求 STARTTLS；空值等同 auto。
func (m *SMTPMailer) effectiveTLS() string {
	mode := strings.ToLower(strings.TrimSpace(m.cfg.TLS))
	switch mode {
	case "starttls", "implicit", "none":
		return mode
	}
	if m.cfg.Port == 465 {
		return "implicit"
	}
	return "starttls"
}

// implicitPlainAuth 是用于“已确认 TLS 连接”的 PLAIN 认证。
// 标准 smtp.PlainAuth 依赖 Client 内部的 TLS 标记；隐式 TLS 下该标记不会置位，
// 会误报 unencrypted connection。只在 mode == implicit 时使用。
type implicitPlainAuth struct {
	username string
	password string
	host     string
}

func (a *implicitPlainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if server.Name != a.host {
		return "", nil, fmt.Errorf("SMTP 主机名不匹配：%q != %q", server.Name, a.host)
	}
	return "PLAIN", []byte("\x00" + a.username + "\x00" + a.password), nil
}

func (a *implicitPlainAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, fmt.Errorf("SMTP 服务器返回了意外的认证挑战")
	}
	return nil, nil
}

func buildMessage(from, to, subject, body string) []byte {
	var b strings.Builder
	b.WriteString("From: ")
	b.WriteString(sanitizeHeader(from))
	b.WriteString("\r\n")
	b.WriteString("To: ")
	b.WriteString(sanitizeHeader(to))
	b.WriteString("\r\n")
	b.WriteString("Subject: ")
	b.WriteString(sanitizeHeader(subject))
	b.WriteString("\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("\r\n")
	b.WriteString(body)
	return []byte(b.String())
}
