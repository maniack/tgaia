package telemetry

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/queue"
)

func TestObserveLLMMetricsAndLog(t *testing.T) {
	m := New([]string{"respond"})
	var out bytes.Buffer
	m.SetLogger(slog.New(slog.NewJSONHandler(&out, nil)))
	ctx := queue.WithJob(context.Background(), queue.Job{Receipt: queue.Receipt{ID: 9842}, Kind: "respond", Attempt: 1})
	done := m.BeginLLM(ctx)
	w := httptest.NewRecorder()
	m.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), "tgaia_llm_inflight 1\n") {
		t.Fatal(w.Body.String())
	}
	done()
	m.ObserveLLM(ctx, llm.Call{Step: "turn:2", Usage: true, CompletionTokens: 300, FinishReason: "stop", Duration: 3 * time.Second, TTFT: time.Second, Outcome: "ok", OfferedTools: []string{"reply", "skip"}})
	m.ObserveLLM(ctx, llm.Call{Step: "fallback_complete:2", ContentBytes: 90000, Duration: 598 * time.Second, Outcome: "llm_timeout", AbortCause: "ceiling", Tail: "secret tail"})
	w = httptest.NewRecorder()
	m.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	body := w.Body.String()
	for _, want := range []string{
		"tgaia_llm_inflight 0\n",
		`tgaia_llm_calls_total{kind="respond",step="turn",finish_reason="stop",outcome="ok"} 1`,
		`tgaia_llm_calls_total{kind="respond",step="fallback_complete",finish_reason="none",outcome="llm_timeout"} 1`,
		`tgaia_llm_completion_tokens_bucket{kind="respond",step="turn",le="256"} 0`,
		`tgaia_llm_completion_tokens_bucket{kind="respond",step="turn",le="1024"} 1`,
		`tgaia_llm_duration_seconds_bucket{kind="respond",step="fallback_complete",le="600"} 1`,
		`tgaia_llm_output_bytes_count{kind="respond",step="fallback_complete"} 1`,
		`tgaia_llm_ttft_seconds_count{kind="respond",step="turn"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %s in\n%s", want, body)
		}
	}
	logs := out.String()
	if !strings.Contains(logs, `"msg":"llm call"`) || !strings.Contains(logs, `"job_id":9842`) || !strings.Contains(logs, `"abort_cause":"ceiling"`) || !strings.Contains(logs, `"offered_tools":"reply,skip"`) {
		t.Fatal(logs)
	}
	if strings.Contains(logs, "secret tail") {
		t.Fatal("tail logged without log_stream_tail")
	}
	out.Reset()
	if err := m.Configure(context.Background(), Options{LogStreamTail: true}); err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.ObserveLLM(ctx, llm.Call{Step: "turn:0", Outcome: "llm_timeout", Tail: "secret tail"})
	if !strings.Contains(out.String(), `"tail":"secret tail"`) {
		t.Fatal(out.String())
	}
}

func TestLLMLabelsAreBounded(t *testing.T) {
	if stepLabel("turn:12") != "turn" || stepLabel("whatever:1") != "other" || stepLabel("") != "none" {
		t.Fatal("step label")
	}
	if finishLabel("weird") != "other" || finishLabel("") != "none" || outcomeLabel("nope") != "other" {
		t.Fatal("finish/outcome label")
	}
}

func TestOTelErrorsCountedAndRateLimited(t *testing.T) {
	m := New([]string{"respond"})
	var out bytes.Buffer
	m.SetLogger(slog.New(slog.NewJSONHandler(&out, nil)))
	for i := 0; i < 3; i++ {
		m.otelError(errors.New("traces export: 401 Unauthorized"))
	}
	if n := strings.Count(out.String(), "opentelemetry error"); n != 1 {
		t.Fatalf("logged %d times: %s", n, out.String())
	}
	w := httptest.NewRecorder()
	m.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), "tgaia_otel_errors_total 3\n") {
		t.Fatal(w.Body.String())
	}
}
