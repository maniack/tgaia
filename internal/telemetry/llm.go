package telemetry

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/queue"
)

// Step labels are bounded: the caller's "turn:3" becomes "turn".
var llmSteps = map[string]bool{"turn": true, "turn_nothink": true, "fallback_complete": true, "plain": true}

var llmFinishes = map[string]bool{"stop": true, "length": true, "tool_calls": true, "content_filter": true}

func stepLabel(step string) string {
	name, _, _ := strings.Cut(step, ":")
	if llmSteps[name] {
		return name
	}
	if name == "" {
		return "none"
	}
	return "other"
}

func finishLabel(reason string) string {
	switch {
	case reason == "":
		return "none"
	case llmFinishes[reason]:
		return reason
	}
	return "other"
}

func outcomeLabel(outcome string) string {
	if outcome == "ok" || failureClasses[outcome] {
		return outcome
	}
	return "other"
}

type histogram struct {
	bounds []float64
	counts []int64 // Per bucket, non-cumulative; the last one is +Inf.
	sum    float64
	total  int64
}

func newHistogram(bounds []float64) *histogram {
	return &histogram{bounds: bounds, counts: make([]int64, len(bounds)+1)}
}

func (h *histogram) observe(v float64) {
	i := sort.SearchFloat64s(h.bounds, v)
	h.counts[i]++
	h.sum += v
	h.total++
}

func (h *histogram) write(w io.Writer, name, labels string) {
	cumulative := int64(0)
	for i, bound := range h.bounds {
		cumulative += h.counts[i]
		fmt.Fprintf(w, "%s_bucket{%s,le=%q} %d\n", name, labels, formatBound(bound), cumulative)
	}
	fmt.Fprintf(w, "%s_bucket{%s,le=\"+Inf\"} %d\n%s_sum{%s} %g\n%s_count{%s} %d\n", name, labels, h.total, name, labels, h.sum, name, labels, h.total)
}

func formatBound(v float64) string { return fmt.Sprintf("%g", v) }

var (
	tokenBounds    = []float64{64, 256, 1024, 2048, 4096, 8192, 16384, 32768}
	byteBounds     = []float64{1 << 10, 4 << 10, 16 << 10, 64 << 10, 256 << 10, 1 << 20}
	durationBounds = []float64{1, 5, 15, 30, 60, 120, 300, 600, 1200}
	ttftBounds     = []float64{0.5, 1, 2, 5, 10, 30, 60, 120}
)

type llmSeries struct {
	tokens, bytes, duration, ttft *histogram
}

type llmMetrics struct {
	mu       sync.Mutex
	calls    map[[4]string]int64 // kind, step, finish_reason, outcome
	prompt   map[string]int64    // kind -> prompt tokens
	cached   map[string]int64    // kind -> prompt tokens served from cache
	series   map[[2]string]*llmSeries
	inflight map[uint64]time.Time
	next     uint64
}

func newLLMMetrics() *llmMetrics {
	return &llmMetrics{calls: map[[4]string]int64{}, prompt: map[string]int64{}, cached: map[string]int64{}, series: map[[2]string]*llmSeries{}, inflight: map[uint64]time.Time{}}
}

func (m *Monitor) kindLabel(ctx context.Context) string {
	job, ok := queue.JobFrom(ctx)
	if !ok {
		return "none"
	}
	if _, known := m.jobs[job.Kind]; known {
		return job.Kind
	}
	return "other"
}

// BeginLLM implements llm.Observer: it tracks the call as in flight, so a
// generation that never ends is visible before it finishes.
func (m *Monitor) BeginLLM(context.Context) func() {
	l := m.llm
	l.mu.Lock()
	l.next++
	id := l.next
	l.inflight[id] = time.Now()
	l.mu.Unlock()
	return func() {
		l.mu.Lock()
		delete(l.inflight, id)
		l.mu.Unlock()
	}
}

// ObserveLLM implements llm.Observer: one log line and the metrics per call.
func (m *Monitor) ObserveLLM(ctx context.Context, call llm.Call) {
	kind, step := m.kindLabel(ctx), stepLabel(call.Step)
	l := m.llm
	l.mu.Lock()
	l.calls[[4]string{kind, step, finishLabel(call.FinishReason), outcomeLabel(call.Outcome)}]++
	s := l.series[[2]string{kind, step}]
	if s == nil {
		s = &llmSeries{tokens: newHistogram(tokenBounds), bytes: newHistogram(byteBounds), duration: newHistogram(durationBounds), ttft: newHistogram(ttftBounds)}
		l.series[[2]string{kind, step}] = s
	}
	if call.Usage {
		s.tokens.observe(float64(call.CompletionTokens))
		l.prompt[kind] += int64(call.PromptTokens)
		l.cached[kind] += int64(call.CachedTokens)
	}
	s.bytes.observe(float64(call.ContentBytes + call.ReasoningBytes))
	s.duration.observe(call.Duration.Seconds())
	if call.TTFT > 0 {
		s.ttft.observe(call.TTFT.Seconds())
	}
	l.mu.Unlock()

	log := m.logger()
	if log == nil {
		return
	}
	attrs := []any{"step", call.Step, "reason", call.Reason, "model", call.Model, "response_id", call.ResponseID, "messages", call.Messages, "input_bytes", call.InputBytes,
		"offered_tools", strings.Join(call.OfferedTools, ","), "tool_choice", call.ToolChoice, "thinking", call.Thinking, "json_schema", call.Schema, "max_tokens", call.MaxTokens,
		"prompt_tokens", call.PromptTokens, "completion_tokens", call.CompletionTokens, "reasoning_tokens", call.ReasoningTokens, "cached_tokens", call.CachedTokens, "usage", call.Usage,
		"finish_reason", call.FinishReason, "limit_reached", call.LimitReached, "tool_calls", strings.Join(call.ToolCalls, ","), "content_bytes", call.ContentBytes, "reasoning_bytes", call.ReasoningBytes, "chunks", call.Chunks,
		"duration_ms", call.Duration.Milliseconds(), "ttft_ms", call.TTFT.Milliseconds(), "outcome", call.Outcome}
	if job, ok := queue.JobFrom(ctx); ok {
		attrs = append([]any{"job_id", job.ID, "attempt", job.Attempt, "kind", job.Kind}, attrs...)
	}
	level := slog.LevelInfo
	if !call.Usage && call.Outcome == "ok" {
		// Without usage a cut-off tool call cannot be told from a complete one.
		level = slog.LevelWarn
	}
	if call.Outcome != "ok" {
		level = slog.LevelWarn
		attrs = append(attrs, "abort_cause", call.AbortCause)
		if m.logTail.Load() && call.Tail != "" {
			// Model output, i.e. user content: only with observability.log_stream_tail.
			attrs = append(attrs, "tail", call.Tail)
		}
	}
	log.Log(ctx, level, "llm call", attrs...)
}

func (m *Monitor) writeLLM(w io.Writer) {
	l := m.llm
	l.mu.Lock()
	defer l.mu.Unlock()
	fmt.Fprintln(w, "# TYPE tgaia_llm_inflight gauge")
	fmt.Fprintf(w, "tgaia_llm_inflight %d\n", len(l.inflight))
	oldest := 0.0
	for _, started := range l.inflight {
		oldest = max(oldest, time.Since(started).Seconds())
	}
	fmt.Fprintln(w, "# TYPE tgaia_llm_oldest_inflight_seconds gauge")
	fmt.Fprintf(w, "tgaia_llm_oldest_inflight_seconds %g\n", oldest)
	if len(l.calls) == 0 {
		return
	}
	keys := make([][4]string, 0, len(l.calls))
	for k := range l.calls {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return strings.Join(keys[i][:], "\x00") < strings.Join(keys[j][:], "\x00") })
	fmt.Fprintln(w, "# TYPE tgaia_llm_calls_total counter")
	for _, k := range keys {
		fmt.Fprintf(w, "tgaia_llm_calls_total{kind=%q,step=%q,finish_reason=%q,outcome=%q} %d\n", k[0], k[1], k[2], k[3], l.calls[k])
	}
	kinds := make([]string, 0, len(l.prompt))
	for k := range l.prompt {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	fmt.Fprintln(w, "# TYPE tgaia_llm_prompt_tokens_total counter\n# TYPE tgaia_llm_cached_prompt_tokens_total counter")
	for _, k := range kinds {
		fmt.Fprintf(w, "tgaia_llm_prompt_tokens_total{kind=%q} %d\ntgaia_llm_cached_prompt_tokens_total{kind=%q} %d\n", k, l.prompt[k], k, l.cached[k])
	}
	series := make([][2]string, 0, len(l.series))
	for k := range l.series {
		series = append(series, k)
	}
	sort.Slice(series, func(i, j int) bool { return series[i][0]+"\x00"+series[i][1] < series[j][0]+"\x00"+series[j][1] })
	for _, metric := range []struct {
		name string
		get  func(*llmSeries) *histogram
	}{
		{"tgaia_llm_completion_tokens", func(s *llmSeries) *histogram { return s.tokens }},
		{"tgaia_llm_output_bytes", func(s *llmSeries) *histogram { return s.bytes }},
		{"tgaia_llm_duration_seconds", func(s *llmSeries) *histogram { return s.duration }},
		{"tgaia_llm_ttft_seconds", func(s *llmSeries) *histogram { return s.ttft }},
	} {
		fmt.Fprintf(w, "# TYPE %s histogram\n", metric.name)
		for _, k := range series {
			metric.get(l.series[k]).write(w, metric.name, fmt.Sprintf("kind=%q,step=%q", k[0], k[1]))
		}
	}
}
