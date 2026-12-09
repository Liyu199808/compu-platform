package notifier

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"log"
	"math/big"
	"net"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/config"
)

type fakeSMTPServer struct {
	listener net.Listener
	tls      *tls.Config

	advertiseStartTLS bool
	implicitTLS       bool
	authFail          bool

	mu        sync.Mutex
	messages  []string
	authCalls []string
}

func newFakeSMTPServer(t *testing.T, implicit, advertiseStartTLS, authFail bool, tlsConfig *tls.Config) *fakeSMTPServer {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听 SMTP 端口失败：%v", err)
	}
	s := &fakeSMTPServer{
		listener:          listener,
		tls:               tlsConfig,
		advertiseStartTLS: advertiseStartTLS,
		implicitTLS:       implicit,
		authFail:          authFail,
	}
	if implicit {
		s.listener = tls.NewListener(listener, tlsConfig)
	}
	go s.serve()
	t.Cleanup(func() {
		_ = s.listener.Close()
	})
	return s
}

func (s *fakeSMTPServer) hostPort() (string, int) {
	host, portText, err := net.SplitHostPort(s.listener.Addr().String())
	if err != nil {
		panic(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		panic(err)
	}
	return host, port
}

func (s *fakeSMTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTPServer) handle(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	write := func(line string) bool {
		if _, err := rw.WriteString(line); err != nil {
			return false
		}
		return rw.Flush() == nil
	}
	if !write("220 localhost ESMTP\r\n") {
		return
	}

	tp := textproto.NewReader(rw.Reader)
	tlsActive := s.implicitTLS
	for {
		line, err := tp.ReadLine()
		if err != nil {
			return
		}
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO"), strings.HasPrefix(upper, "HELO"):
			if s.advertiseStartTLS && !tlsActive {
				write("250-localhost\r\n250-STARTTLS\r\n250 AUTH PLAIN\r\n")
			} else {
				write("250-localhost\r\n250 AUTH PLAIN\r\n")
			}
		case upper == "STARTTLS":
			if !s.advertiseStartTLS {
				write("502 not supported\r\n")
				continue
			}
			if !write("220 ready\r\n") {
				return
			}
			tlsConn := tls.Server(conn, s.tls)
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			rw = bufio.NewReadWriter(bufio.NewReader(tlsConn), bufio.NewWriter(tlsConn))
			write = func(line string) bool {
				if _, err := rw.WriteString(line); err != nil {
					return false
				}
				return rw.Flush() == nil
			}
			tp = textproto.NewReader(rw.Reader)
			tlsActive = true
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			fields := strings.Fields(line)
			payload := ""
			if len(fields) >= 3 {
				payload = fields[2]
			} else {
				write("334 \r\n")
				payload, _ = tp.ReadLine()
			}
			s.mu.Lock()
			s.authCalls = append(s.authCalls, payload)
			s.mu.Unlock()
			if s.authFail {
				write("535 auth failed\r\n")
			} else {
				write("235 ok\r\n")
			}
		case strings.HasPrefix(upper, "MAIL FROM"):
			write("250 ok\r\n")
		case strings.HasPrefix(upper, "RCPT TO"):
			write("250 ok\r\n")
		case upper == "DATA":
			write("354 end with .\r\n")
			data, err := tp.ReadDotBytes()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.messages = append(s.messages, string(data))
			s.mu.Unlock()
			write("250 queued\r\n")
		case upper == "RSET", upper == "NOOP":
			write("250 ok\r\n")
		case upper == "QUIT":
			write("221 bye\r\n")
			return
		default:
			write("250 ok\r\n")
		}
	}
}

func (s *fakeSMTPServer) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.messages...)
}

func selfSignedServerTLS(t *testing.T) *tls.Config {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成私钥失败：%v", err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败：%v", err)
	}
	return &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		MinVersion:   tls.VersionTLS12,
	}
}

func insecureClientTLS() *tls.Config {
	return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
}

func TestSMTPMailerSendsPlain(t *testing.T) {
	server := newFakeSMTPServer(t, false, false, false, nil)
	host, port := server.hostPort()

	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: host, Port: port, TLS: "none", From: "noreply@example.com",
	}, log.New(&syncBuffer{}, "", 0))

	if err := mailer.Send(context.Background(), "alice@example.com", "subject-x", "body-y"); err != nil {
		t.Fatalf("Send 失败：%v", err)
	}
	messages := server.snapshot()
	if len(messages) != 1 {
		t.Fatalf("邮件数 = %d", len(messages))
	}
	for _, want := range []string{"Subject: subject-x", "body-y", "To: alice@example.com"} {
		if !strings.Contains(messages[0], want) {
			t.Fatalf("邮件缺少 %q：%q", want, messages[0])
		}
	}
}

func TestSMTPMailerSendsSTARTTLS(t *testing.T) {
	serverTLS := selfSignedServerTLS(t)
	server := newFakeSMTPServer(t, false, true, false, serverTLS)
	host, port := server.hostPort()

	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: host, Port: port, TLS: "starttls", From: "noreply@example.com",
		Username: "user", Password: "pass",
	}, log.New(&syncBuffer{}, "", 0))
	mailer.tlsConfig = insecureClientTLS()

	if err := mailer.Send(context.Background(), "alice@example.com", "starttls", "body"); err != nil {
		t.Fatalf("STARTTLS Send 失败：%v", err)
	}
	if got := len(server.snapshot()); got != 1 {
		t.Fatalf("邮件数 = %d", got)
	}
}

func TestSMTPMailerSendsImplicitTLS(t *testing.T) {
	serverTLS := selfSignedServerTLS(t)
	server := newFakeSMTPServer(t, true, false, false, serverTLS)
	host, port := server.hostPort()

	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: host, Port: port, TLS: "implicit", From: "noreply@example.com",
		Username: "user", Password: "pass",
	}, log.New(&syncBuffer{}, "", 0))
	mailer.tlsConfig = insecureClientTLS()

	if err := mailer.Send(context.Background(), "alice@example.com", "implicit", "body"); err != nil {
		t.Fatalf("implicit TLS Send 失败：%v", err)
	}
	if got := len(server.snapshot()); got != 1 {
		t.Fatalf("邮件数 = %d", got)
	}
}

func TestSMTPMailerAuthFailure(t *testing.T) {
	server := newFakeSMTPServer(t, false, false, true, nil)
	host, port := server.hostPort()

	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: host, Port: port, TLS: "none", From: "noreply@example.com",
		Username: "user", Password: "wrong",
	}, log.New(&syncBuffer{}, "", 0))

	err := mailer.Send(context.Background(), "alice@example.com", "s", "b")
	if err == nil || !strings.Contains(err.Error(), "SMTP 认证失败") {
		t.Fatalf("认证失败应返回错误：%v", err)
	}
}

func TestSMTPMailerRequiresSTARTTLS(t *testing.T) {
	server := newFakeSMTPServer(t, false, false, false, nil)
	host, port := server.hostPort()

	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: host, Port: port, TLS: "starttls", From: "noreply@example.com",
	}, log.New(&syncBuffer{}, "", 0))

	err := mailer.Send(context.Background(), "alice@example.com", "s", "b")
	if err == nil || !strings.Contains(err.Error(), "不支持 STARTTLS") {
		t.Fatalf("服务器不支持 STARTTLS 时应报错：%v", err)
	}
}

func TestSMTPMailerTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败：%v", err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		time.Sleep(2 * time.Second)
		_ = conn.Close()
	}()

	host, portText, _ := net.SplitHostPort(listener.Addr().String())
	port, _ := strconv.Atoi(portText)
	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: host, Port: port, TLS: "none", From: "noreply@example.com",
	}, log.New(&syncBuffer{}, "", 0))

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := mailer.Send(ctx, "alice@example.com", "s", "b"); err == nil {
		t.Fatal("服务器不响应时应返回超时错误")
	}
}

func TestSMTPMailerSkipsWithoutFrom(t *testing.T) {
	buf := &syncBuffer{}
	mailer := NewSMTPMailer(config.SMTPConfig{
		Host: "127.0.0.1", Port: 1, TLS: "none",
	}, log.New(buf, "", 0))

	if err := mailer.Send(context.Background(), "alice@example.com", "s", "b"); err != nil {
		t.Fatalf("未配置 SMTP_FROM 时应跳过：%v", err)
	}
	if !strings.Contains(buf.String(), "SMTP_FROM") {
		t.Fatalf("应记录跳过原因：%q", buf.String())
	}
}
