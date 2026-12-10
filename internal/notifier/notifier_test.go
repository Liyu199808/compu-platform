package notifier

import (
	"bytes"
	"context"
	"errors"
	"log"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/config"
	"github.com/Liyu199808/compu-platform/internal/domain"
	"github.com/Liyu199808/compu-platform/internal/eventhub"
)

type recordingHub struct {
	mu     sync.Mutex
	events []eventhub.Event
}

func (h *recordingHub) Publish(ev eventhub.Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, ev)
}

func (h *recordingHub) snapshot() []eventhub.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]eventhub.Event(nil), h.events...)
}

type mailCall struct {
	to      string
	subject string
	body    string
}

type recordingSender struct {
	mu    sync.Mutex
	calls []mailCall
	err   error
	done  chan struct{}
}

func newRecordingSender() *recordingSender {
	return &recordingSender{done: make(chan struct{}, 8)}
}

func (s *recordingSender) Send(_ context.Context, to, subject, body string) error {
	s.mu.Lock()
	s.calls = append(s.calls, mailCall{to: to, subject: subject, body: body})
	s.mu.Unlock()
	select {
	case s.done <- struct{}{}:
	default:
	}
	return s.err
}

func (s *recordingSender) wait(t *testing.T) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(time.Second):
		t.Fatal("等待邮件发送超时")
	}
}

func (s *recordingSender) snapshot() []mailCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]mailCall(nil), s.calls...)
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

func TestCompositeNotifierPublishesOnceAndEmails(t *testing.T) {
	hub := &recordingHub{}
	sender := newRecordingSender()
	notifier := NewCompositeNotifier(hub, sender, slog.New(slog.NewTextHandler(&syncBuffer{}, nil)))

	email := "alice@example.com"
	finished := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	node := "node-a"
	task := domain.Task{
		ID:         "task-1",
		OwnerID:    "user-1",
		Name:       "train",
		GPUCount:   2,
		Status:     domain.TaskCompleted,
		NodeName:   &node,
		FinishedAt: &finished,
	}
	user := domain.User{ID: "user-1", Username: "alice", Email: &email, EmailNotify: true}

	notifier.TaskCompleted(context.Background(), task, user)
	sender.wait(t)

	events := hub.snapshot()
	if len(events) != 1 {
		t.Fatalf("站内事件数量不符：got=%d want=1", len(events))
	}
	if events[0].Type != eventhub.TypeTaskUpdated || events[0].OwnerID != "user-1" {
		t.Fatalf("站内事件不符：%+v", events[0])
	}
	payload, ok := events[0].Payload.(eventhub.TaskUpdatedPayload)
	if !ok {
		t.Fatalf("payload 类型不符：%T", events[0].Payload)
	}
	if payload.ID != "task-1" || payload.Status != string(domain.TaskCompleted) || payload.GPUCount != 2 {
		t.Fatalf("payload 内容不符：%+v", payload)
	}

	calls := sender.snapshot()
	if len(calls) != 1 {
		t.Fatalf("邮件数量不符：got=%d want=1", len(calls))
	}
	if calls[0].to != email || !strings.Contains(calls[0].subject, "train") {
		t.Fatalf("邮件内容不符：%+v", calls[0])
	}
	if !strings.Contains(calls[0].body, "task-1") || !strings.Contains(calls[0].body, "node-a") {
		t.Fatalf("邮件正文缺少关键字段：%q", calls[0].body)
	}
}

func TestCompositeNotifierSkipsEmailWhenDisabled(t *testing.T) {
	hub := &recordingHub{}
	sender := newRecordingSender()
	notifier := NewCompositeNotifier(hub, sender, slog.New(slog.NewTextHandler(&syncBuffer{}, nil)))

	email := "alice@example.com"
	task := domain.Task{ID: "task-1", OwnerID: "user-1", Name: "train", Status: domain.TaskCompleted}

	notifier.TaskCompleted(context.Background(), task, domain.User{ID: "user-1", Email: &email, EmailNotify: false})

	if got := len(hub.snapshot()); got != 1 {
		t.Fatalf("站内事件应仍然发送：got=%d", got)
	}
	time.Sleep(50 * time.Millisecond)
	if got := len(sender.snapshot()); got != 0 {
		t.Fatalf("EmailNotify=false 不应发邮件：got=%d", got)
	}
}

func TestCompositeNotifierLogsEmailFailure(t *testing.T) {
	buf := &syncBuffer{}
	sender := newRecordingSender()
	sender.err = errors.New("boom")
	notifier := NewCompositeNotifier(nil, sender, slog.New(slog.NewTextHandler(buf, nil)))

	email := "alice@example.com"
	notifier.TaskCompleted(context.Background(), domain.Task{ID: "task-1", OwnerID: "u"}, domain.User{
		ID: "u", Email: &email, EmailNotify: true,
	})
	sender.wait(t)

	deadline := time.Now().Add(time.Second)
	for !strings.Contains(buf.String(), "发送完成通知邮件失败") {
		if time.Now().After(deadline) {
			t.Fatalf("未记录邮件失败日志：%q", buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSMTPLogMailerContent(t *testing.T) {
	buf := &syncBuffer{}
	mailer := NewSMTPMailer(config.SMTPConfig{Host: "log"}, log.New(buf, "", 0))

	if err := mailer.Send(context.Background(), "alice@example.com", "subject-x", "body-y"); err != nil {
		t.Fatalf("log 模式不应返回错误：%v", err)
	}
	got := buf.String()
	for _, want := range []string{"alice@example.com", "subject-x", "body-y"} {
		if !strings.Contains(got, want) {
			t.Fatalf("日志缺少 %q：%q", want, got)
		}
	}
}

func TestSMTPMailerEffectiveTLS(t *testing.T) {
	cases := []struct {
		name string
		tls  string
		port int
		want string
	}{
		{"auto 587 -> starttls", "", 587, "starttls"},
		{"auto 465 -> implicit", "auto", 465, "implicit"},
		{"explicit starttls wins over port", "starttls", 465, "starttls"},
		{"explicit implicit wins over port", "implicit", 587, "implicit"},
		{"none", "none", 587, "none"},
		{"unknown falls back to auto", "ssl", 465, "implicit"},
	}
	for _, tc := range cases {
		mailer := NewSMTPMailer(config.SMTPConfig{Host: "smtp.example.com", Port: tc.port, TLS: tc.tls}, nil)
		if got := mailer.effectiveTLS(); got != tc.want {
			t.Fatalf("%s: effectiveTLS() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSMTPMailerSkipsWhenUnconfigured(t *testing.T) {
	buf := &syncBuffer{}
	mailer := NewSMTPMailer(config.SMTPConfig{Host: ""}, log.New(buf, "", 0))

	if err := mailer.Send(context.Background(), "alice@example.com", "s", "b"); err != nil {
		t.Fatalf("未配置时不应返回错误：%v", err)
	}
	if got := buf.String(); got != "" {
		t.Fatalf("未配置时不应写日志：%q", got)
	}
}

func TestCompletionMessageSanitizesHeader(t *testing.T) {
	subject, body := CompletionMessage(domain.Task{
		ID:       "task-1",
		Name:     "evil\r\nBcc: victim@example.com",
		GPUCount: 1,
	})

	if strings.ContainsAny(subject, "\r\n") {
		t.Fatalf("主题不应包含 CR/LF：%q", subject)
	}
	if !strings.Contains(body, "evil  Bcc: victim@example.com") {
		t.Fatalf("正文中的任务名未按预期清洗：%q", body)
	}
}
