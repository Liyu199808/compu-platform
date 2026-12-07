package notifier

import (
	"context"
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
	cfg    config.SMTPConfig
	logger *log.Logger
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

	addr := net.JoinHostPort(rawHost, strconv.Itoa(m.cfg.Port))
	conn, err := net.DialTimeout("tcp", addr, emailTimeout)
	if err != nil {
		return fmt.Errorf("连接 SMTP 失败：%w", err)
	}

	// DialTimeout 只覆盖建连；认证与发送同样需要上限，否则可能无限挂起。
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

	if m.cfg.Username != "" {
		auth := smtp.PlainAuth("", m.cfg.Username, m.cfg.Password, rawHost)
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
