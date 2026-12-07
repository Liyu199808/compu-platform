package notifier

import (
	"strings"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/domain"
)

func TestCompletionMessageForFailedTask(t *testing.T) {
	reason := "OOMKilled"
	node := "node-a"
	finished := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)

	subject, body := CompletionMessage(domain.Task{
		ID:         "task-failed",
		Name:       "train-4gpu",
		GPUCount:   4,
		NodeName:   &node,
		FinishedAt: &finished,
		FailReason: &reason,
	})

	if !strings.Contains(subject, "任务失败") {
		t.Fatalf("失败任务主题应包含“任务失败”，实际 %q", subject)
	}
	if strings.Contains(subject, "已完成") {
		t.Fatalf("失败任务主题不应出现“已完成”，实际 %q", subject)
	}
	if !strings.Contains(body, "任务失败。") {
		t.Fatalf("失败任务正文应以失败开头，实际 %q", body)
	}
	if !strings.Contains(body, "失败原因：OOMKilled") {
		t.Fatalf("失败任务正文应包含失败原因，实际 %q", body)
	}
}

func TestCompletionMessageForSuccessfulTask(t *testing.T) {
	subject, body := CompletionMessage(domain.Task{
		ID:       "task-ok",
		Name:     "train-1gpu",
		GPUCount: 1,
	})

	if !strings.Contains(subject, "任务已完成") {
		t.Fatalf("成功任务主题应包含“任务已完成”，实际 %q", subject)
	}
	if !strings.Contains(body, "任务已完成。") {
		t.Fatalf("成功任务正文应包含完成语义，实际 %q", body)
	}
	if strings.Contains(body, "失败原因") {
		t.Fatalf("成功任务正文不应包含失败原因，实际 %q", body)
	}
}
