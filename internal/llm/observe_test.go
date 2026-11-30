package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/maniack/tgaia/internal/config"
	"github.com/maniack/tgaia/internal/queue"
)

type recorder struct {
	mu     sync.Mutex
	calls  []Call
	begun  int
	ended  int
	active bool
}

func (r *recorder) BeginLLM(context.Context) func() {
	r.mu.Lock()
	r.begun++
	r.mu.Unlock()
	return func() { r.mu.Lock(); r.ended++; r.mu.Unlock() }
}
func (r *recorder) ObserveLLM(_ context.Context, c Call) {
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
}

func TestObserverReceivesUsageAndSpanAttributes(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	oldProvider, oldPropagator := otel.GetTracerProvider(), otel.GetTextMapPropagator()
	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	defer func() { otel.SetTracerProvider(oldProvider); otel.SetTextMapPropagator(oldPropagator) }()

	traceparent := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceparent = r.Header.Get("traceparent")
		sse(w,
			`{"id":"chatcmpl-abc123","model":"gemma","choices":[{"delta":{"role":"assistant","reasoning_content":"hmm"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"reply","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":7,"completion_tokens_details":{"reasoning_tokens":3}}}`,
		)
	}))
	defer server.Close()
	client, err := New(server.URL, "m", config.NewSecret(""))
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	client.SetObserver(rec)
	ctx := WithStep(queue.WithJob(context.Background(), queue.Job{Receipt: queue.Receipt{ID: 42}, Kind: "respond", Attempt: 2}), "turn:1")
	if _, err := client.CompleteTools(ctx, []Message{{Role: "user", Content: "secret prompt"}}, []Tool{{Type: "function", Function: ToolFunction{Name: "reply"}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(traceparent, "00-") {
		t.Fatalf("traceparent not propagated: %q", traceparent)
	}
	if rec.begun != 1 || rec.ended != 1 || len(rec.calls) != 1 {
		t.Fatalf("observer calls: %+v", rec)
	}
	c := rec.calls[0]
	if c.Step != "turn:1" || c.Outcome != "ok" || !c.Usage || c.PromptTokens != 100 || c.CompletionTokens != 7 || c.ReasoningTokens != 3 || c.FinishReason != "tool_calls" || c.Thinking != "on" || c.ToolChoice != "auto" {
		t.Fatalf("call record: %+v", c)
	}
	if len(c.ToolCalls) != 1 || c.ToolCalls[0] != "reply" || len(c.OfferedTools) != 1 || c.ReasoningBytes != 3 || c.TTFT <= 0 || c.Tail != "" {
		t.Fatalf("call record: %+v", c)
	}
	spans := exporter.GetSpans()
	if len(spans) != 1 || spans[0].Name != "chat m" {
		t.Fatalf("spans: %+v", spans)
	}
	attrs := map[string]string{}
	for _, kv := range spans[0].Attributes {
		attrs[string(kv.Key)] = kv.Value.Emit()
		if strings.Contains(kv.Value.Emit(), "secret prompt") {
			t.Fatal("prompt leaked into span")
		}
	}
	for key, want := range map[string]string{"gen_ai.usage.output_tokens": "7", "gen_ai.usage.input_tokens": "100", "tgaia.step": "turn:1", "tgaia.job.id": "42", "gen_ai.response.finish_reasons": `["tool_calls"]`, "gen_ai.response.id": "chatcmpl-abc123", "gen_ai.response.model": "gemma"} {
		if attrs[key] != want {
			t.Fatalf("%s = %q, want %q (all: %v)", key, attrs[key], want, attrs)
		}
	}
}

func TestAbortedStreamKeepsPartialAndDetail(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		for i := 0; i < 3; i++ {
			_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"loop "}}]}` + "\n\n"))
			flusher.Flush()
		}
		select { // Then go silent until the idle watchdog fires.
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()
	cfg := config.App{Limits: map[string]string{"llm_timeout": "5s", "llm_first_token_timeout": "1s", "llm_idle_timeout": "200ms"}}
	client, err := NewWithLimits(server.URL, "m", config.NewSecret(""), cfg)
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	client.SetObserver(rec)
	_, err = client.Complete(WithStep(context.Background(), "fallback_complete:3"), []Message{{Role: "user", Content: "x"}})
	if class, terminal := queue.Classify(err); class != ClassTimeout || !terminal {
		t.Fatalf("class %q terminal %v", class, terminal)
	}
	partial, ok := PartialOf(err)
	if !ok || partial.AbortCause != "idle" || partial.Content != "loop loop loop " || partial.ContentBytes != 15 {
		t.Fatalf("partial: %+v ok=%v", partial, ok)
	}
	if d := queue.Detail(err); !strings.Contains(d, "step:fallback_complete:3") || !strings.Contains(d, "abort:idle") || !strings.Contains(d, "out_bytes:15") {
		t.Fatalf("detail: %q", d)
	}
	if len(rec.calls) != 1 || rec.calls[0].AbortCause != "idle" || rec.calls[0].Outcome != ClassTimeout || rec.calls[0].Tail != "loop loop loop " {
		t.Fatalf("call: %+v", rec.calls)
	}
}

func TestParentCancellationIsAbortCauseCtx(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"choices":[{"delta":{"content":"a"}}]}` + "\n\n"))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client, err := New(server.URL, "m", config.NewSecret(""))
	if err != nil {
		t.Fatal(err)
	}
	rec := &recorder{}
	client.SetObserver(rec)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err = client.Complete(ctx, []Message{{Role: "user", Content: "x"}})
	if class, _ := queue.Classify(err); class != "job_timeout" {
		t.Fatalf("class %q (%v)", class, err)
	}
	if p, ok := PartialOf(err); !ok || p.AbortCause != "ctx" {
		t.Fatalf("partial %+v", p)
	}
	if queue.Detail(err) == "" || len(rec.calls) != 1 || rec.calls[0].AbortCause != "ctx" {
		t.Fatalf("detail %q calls %+v", queue.Detail(err), rec.calls)
	}
}

func TestExhaustedBudgetIsTruncationWhateverTheFinishReason(t *testing.T) {
	for _, finish := range []string{"tool_calls", "stop"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sse(w,
				`{"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"save","arguments":"{\"summary\":\"История Рима — на берегах Тибра\"}"}}]}}]}`,
				`{"choices":[{"delta":{},"finish_reason":"`+finish+`"}]}`,
				`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":40}}`,
			)
		}))
		client, err := New(server.URL, "m", config.NewSecret(""))
		if err != nil {
			t.Fatal(err)
		}
		rec := &recorder{}
		client.SetObserver(rec)
		_, err = client.CompleteTools(WithOutputBudget(context.Background(), 40), []Message{{Role: "user", Content: "x"}}, []Tool{{Type: "function", Function: ToolFunction{Name: "save"}}})
		server.Close()
		if class, terminal := queue.Classify(err); class != ClassTruncated || !terminal {
			t.Fatalf("%s: class %q terminal %v", finish, class, terminal)
		}
		if len(rec.calls) != 1 || !rec.calls[0].LimitReached || rec.calls[0].FinishReason != finish {
			t.Fatalf("%s: call %+v", finish, rec.calls)
		}
	}
	// One token under the budget is a complete call.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"choices":[{"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"save","arguments":"{}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":10,"completion_tokens":39}}`,
		)
	}))
	defer server.Close()
	client, _ := New(server.URL, "m", config.NewSecret(""))
	if _, err := client.CompleteTools(WithOutputBudget(context.Background(), 40), []Message{{Role: "user", Content: "x"}}, []Tool{{Type: "function", Function: ToolFunction{Name: "save"}}}); err != nil {
		t.Fatal(err)
	}
}
