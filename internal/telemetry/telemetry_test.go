package telemetry

import (
	"context"
	"errors"
	"github.com/maniack/tgaia/internal/queue"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJobMetricsAndTrace(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	p := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	old := otel.GetTracerProvider()
	otel.SetTracerProvider(p)
	defer otel.SetTracerProvider(old)
	defer p.Shutdown(context.Background())
	m := New([]string{"respond"})
	err := m.Handle(context.Background(), queue.Job{Kind: "respond"}, func(context.Context, queue.Job) error { return errors.New("secret failure text") })
	if err == nil {
		t.Fatal("lost error")
	}
	w := httptest.NewRecorder()
	m.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), `tgaia_job_errors_total{kind="respond"} 1`) {
		t.Fatal(w.Body.String())
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "job.respond" || spans[0].Status.Description != "handler failed: handler_error" || strings.Contains(spans[0].Status.Description, "secret") {
		t.Fatal(spans)
	}
}

func TestRunMetricsRecorded(t *testing.T) {
	m := New([]string{"respond"})
	err := m.Handle(context.Background(), queue.Job{Kind: "respond"}, func(ctx context.Context, _ queue.Job) error {
		jm := JobMetricsFromContext(ctx)
		if jm == nil {
			t.Fatal("JobMetrics not in context")
		}
		jm.Rounds = 3
		jm.DeniedCalls = 1
		jm.Terminal = "reply"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	m.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	for _, want := range []string{
		`tgaia_job_rounds_total{kind="respond"} 3`,
		`tgaia_job_denied_calls_total{kind="respond"} 1`,
		`tgaia_job_terminal_total{kind="respond",terminal="reply"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q in:\n%s", want, body)
		}
	}
}

func TestOutcomeMetrics(t *testing.T) {
	m := New([]string{"compact"})
	job := queue.Job{Kind: "compact", Attempt: 1, MaxAttempts: 3}
	_ = m.Handle(context.Background(), job, func(ctx context.Context, _ queue.Job) error {
		jm := JobMetricsFromContext(ctx)
		jm.Bot = "walrus"
		jm.CountDenied("unknown_tool")
		jm.CountDenied("made_up")
		jm.CountLines("event", "tool", 2)
		jm.CountFallback("prose")
		jm.Review = "enqueued"
		jm.Success = append(jm.Success, "memory_compaction")
		return nil
	})
	_ = m.Handle(context.Background(), job, func(ctx context.Context, _ queue.Job) error {
		JobMetricsFromContext(ctx).Bot = "walrus"
		return errors.New("boom")
	})
	w := httptest.NewRecorder()
	m.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	for _, want := range []string{
		`tgaia_job_results_total{kind="compact",bot="walrus",status="completed"} 1`,
		`tgaia_job_results_total{kind="compact",bot="walrus",status="retry"} 1`,
		`tgaia_tool_denied_total{kind="compact",reason="unknown_tool"} 1`,
		`tgaia_tool_denied_total{kind="compact",reason="other"} 1`,
		`tgaia_memory_lines_written_total{bot="walrus",kind="event",source="tool"} 2`,
		`tgaia_compaction_fallback_total{reason="prose"} 1`,
		`tgaia_behavior_review_enqueued_total{bot="walrus",result="enqueued"} 1`,
		`tgaia_memory_compaction_last_success_timestamp_seconds{bot="walrus"}`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in\n%s", want, body)
		}
	}
}
