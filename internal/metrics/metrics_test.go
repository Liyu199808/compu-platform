package metrics_test

import (
	"context"
	"testing"
	"time"

	"github.com/Liyu199808/compu-platform/internal/metrics"

	dto "github.com/prometheus/client_model/go"
)

func gatherFamily(t *testing.T, m *metrics.Metrics, name string) *dto.MetricFamily {
	t.Helper()
	families, err := m.Registry().Gather()
	if err != nil {
		t.Fatalf("Gather() 失败：%v", err)
	}
	for _, family := range families {
		if family.GetName() == name {
			return family
		}
	}
	t.Fatalf("未找到指标 %s", name)
	return nil
}

func counterValue(t *testing.T, m *metrics.Metrics, name string) float64 {
	t.Helper()
	family := gatherFamily(t, m, name)
	if len(family.GetMetric()) == 0 {
		t.Fatalf("指标 %s 没有样本", name)
	}
	return family.GetMetric()[0].GetCounter().GetValue()
}

func gaugeValue(t *testing.T, m *metrics.Metrics, name string) float64 {
	t.Helper()
	family := gatherFamily(t, m, name)
	if len(family.GetMetric()) == 0 {
		t.Fatalf("指标 %s 没有样本", name)
	}
	return family.GetMetric()[0].GetGauge().GetValue()
}

func TestTaskEmailAndSSEMetrics(t *testing.T) {
	m := metrics.New()

	m.TaskSubmitted()
	m.TaskSubmitted()
	m.TaskCompleted()
	m.TaskCanceled()
	m.TaskFailed()
	m.EmailEnqueued()
	m.EmailSent("success")
	m.EmailSent("failure")
	m.EmailDropped()
	m.SSEConnection(1)
	m.ObserveScheduler(12 * time.Millisecond)

	if got := counterValue(t, m, "cp_tasks_submitted_total"); got != 2 {
		t.Fatalf("submitted = %v", got)
	}
	if got := counterValue(t, m, "cp_tasks_completed_total"); got != 1 {
		t.Fatalf("completed = %v", got)
	}
	if got := counterValue(t, m, "cp_tasks_canceled_total"); got != 1 {
		t.Fatalf("canceled = %v", got)
	}
	if got := counterValue(t, m, "cp_tasks_failed_total"); got != 1 {
		t.Fatalf("failed = %v", got)
	}
	if got := counterValue(t, m, "cp_email_enqueued_total"); got != 1 {
		t.Fatalf("email enqueued = %v", got)
	}
	if got := counterValue(t, m, "cp_email_dropped_total"); got != 1 {
		t.Fatalf("email dropped = %v", got)
	}
	if got := gaugeValue(t, m, "cp_sse_connections"); got != 1 {
		t.Fatalf("sse = %v", got)
	}

	emailSent := gatherFamily(t, m, "cp_email_sent_total")
	if len(emailSent.GetMetric()) != 2 {
		t.Fatalf("email_sent 样本数 = %d", len(emailSent.GetMetric()))
	}

	scheduler := gatherFamily(t, m, "cp_scheduler_duration_seconds")
	if got := scheduler.GetMetric()[0].GetHistogram().GetSampleCount(); got != 1 {
		t.Fatalf("scheduler sample count = %d", got)
	}
}

func TestHTTPMetrics(t *testing.T) {
	m := metrics.New()
	m.HTTPInFlight(2)
	m.ObserveHTTPRequest("GET", "/api/tasks", 200, 20*time.Millisecond)
	m.ObserveHTTPRequest("GET", "/api/events", 200, time.Second)

	if got := gaugeValue(t, m, "cp_http_in_flight"); got != 2 {
		t.Fatalf("in-flight = %v", got)
	}

	requests := gatherFamily(t, m, "cp_http_requests_total")
	if len(requests.GetMetric()) != 2 {
		t.Fatalf("http_requests 样本数 = %d", len(requests.GetMetric()))
	}

	duration := gatherFamily(t, m, "cp_http_request_duration_seconds")
	if len(duration.GetMetric()) != 1 {
		t.Fatalf("SSE 不应计入延迟直方图：样本数 = %d", len(duration.GetMetric()))
	}
	if got := duration.GetMetric()[0].GetHistogram().GetSampleCount(); got != 1 {
		t.Fatalf("duration sample count = %d", got)
	}
}

func TestClusterCollector(t *testing.T) {
	m := metrics.New()
	m.RegisterClusterCollector(func(context.Context) (metrics.ClusterStats, error) {
		return metrics.ClusterStats{Queued: 3, Running: 4, UsedGPUs: 5, TotalGPUs: 8}, nil
	})

	cases := map[string]float64{
		"cp_queue_depth":   3,
		"cp_running_tasks": 4,
		"cp_gpu_used":      5,
		"cp_gpu_total":     8,
	}
	for name, want := range cases {
		if got := gaugeValue(t, m, name); got != want {
			t.Fatalf("%s = %v, want %v", name, got, want)
		}
	}
}

func TestClusterCollectorSkipsOnError(t *testing.T) {
	m := metrics.New()
	m.RegisterClusterCollector(func(context.Context) (metrics.ClusterStats, error) {
		return metrics.ClusterStats{}, context.Canceled
	})

	families, err := m.Registry().Gather()
	if err != nil {
		t.Fatalf("Gather() 失败：%v", err)
	}
	for _, family := range families {
		switch family.GetName() {
		case "cp_queue_depth", "cp_running_tasks", "cp_gpu_used", "cp_gpu_total":
			t.Fatalf("读取失败时不应输出 %s", family.GetName())
		}
	}
}
