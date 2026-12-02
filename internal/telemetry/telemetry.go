// Package telemetry exposes bounded, content-free metrics and OTLP traces.
package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/maniack/tgaia/internal/queue"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// JobMetrics is injected into the handler context by Monitor.Handle so that
// Engine can record per-job run statistics without a direct dependency on Monitor.
type JobMetrics struct {
	Rounds      int64
	DeniedCalls int64
	Terminal    string
	// Bot is the configured bot name; set by the engine for labelled metrics.
	Bot string
	// Denied counts refused tool calls by reason (unknown_tool, not_offered, …).
	Denied map[string]int64
	// MemoryLines counts stored memory lines by [line kind, source].
	MemoryLines map[[2]string]int64
	// Fallbacks counts compactions that did not end in a usable memory_compaction call,
	// by reason (prose, invalid_args).
	Fallbacks map[string]int64
	// Review is the behaviour review decision of a compaction: enqueued,
	// deduped, skipped or failed; empty when none was taken.
	Review string
	// Success names outcomes that completed in this job (memory_compaction,
	// behavior_review); exported as last-success timestamps per bot.
	Success []string
}

func (j *JobMetrics) CountDenied(reason string) {
	if j.Denied == nil {
		j.Denied = map[string]int64{}
	}
	j.Denied[reason]++
}

func (j *JobMetrics) CountLines(kind, source string, n int) {
	if j.MemoryLines == nil {
		j.MemoryLines = map[[2]string]int64{}
	}
	j.MemoryLines[[2]string{kind, source}] += int64(n)
}

func (j *JobMetrics) CountFallback(reason string) {
	if j.Fallbacks == nil {
		j.Fallbacks = map[string]int64{}
	}
	j.Fallbacks[reason]++
}

type jobMetricsKey struct{}

// WithJobMetrics returns a child context carrying a *JobMetrics and the pointer.
func WithJobMetrics(ctx context.Context) (context.Context, *JobMetrics) {
	m := &JobMetrics{}
	return context.WithValue(ctx, jobMetricsKey{}, m), m
}

// JobMetricsFromContext retrieves the *JobMetrics injected by Monitor.Handle.
// Returns nil when called outside a monitored handler.
func JobMetricsFromContext(ctx context.Context) *JobMetrics {
	v, _ := ctx.Value(jobMetricsKey{}).(*JobMetrics)
	return v
}

type measurement struct {
	count, failures, nanos, inflight atomic.Int64
	rounds, denied                   atomic.Int64
	mu                               sync.Mutex
	classes                          map[string]int64
	terminals                        map[string]int64
}

type claimCounters struct {
	claimed, empty, errors atomic.Int64
	lastTs                 atomic.Int64 // unix seconds of last successful claim
}

// outcomes are the labelled per-bot counters fed by JobMetrics. Labels are
// bounded: kind and bot come from configuration, reasons from fixed sets.
type outcomes struct {
	mu          sync.Mutex
	results     map[[3]string]int64 // kind, bot, status
	denied      map[[2]string]int64 // kind, reason
	memoryLines map[[3]string]int64 // bot, kind, source
	fallbacks   map[string]int64    // reason
	reviews     map[[2]string]int64 // bot, result
	lastSuccess map[[2]string]int64 // what, bot -> unix seconds
}

var deniedReasons = map[string]bool{"unknown_tool": true, "not_offered": true, "budget_spent": true, "schema_invalid": true, "retired": true, "repeated": true, "no_session": true, "after_uncertain": true}

func bounded(value string, allowed map[string]bool) string {
	if allowed[value] {
		return value
	}
	return "other"
}

type Monitor struct {
	WorkerRunning atomic.Bool
	outcomes      outcomes
	mu            sync.Mutex
	endpoint      string
	ratio         float64
	provider      *sdktrace.TracerProvider
	llm           *llmMetrics
	log           atomic.Pointer[slog.Logger]
	logTail       atomic.Bool
	otelErrors    atomic.Int64
	otelLogged    atomic.Int64 // Unix seconds of the last logged OTel error.
	handlerOnce   sync.Once
	jobs          map[string]*measurement
	kinds         []string
	claims        claimCounters
	settleMu      sync.Mutex
	settleErrors  map[string]int64 // op -> count
}

// New creates a Monitor that tracks the given job kinds.
func New(kinds []string) *Monitor {
	jobs := make(map[string]*measurement, len(kinds))
	for _, k := range kinds {
		jobs[k] = &measurement{classes: map[string]int64{}, terminals: map[string]int64{}}
	}
	ks := make([]string, len(kinds))
	copy(ks, kinds)
	sort.Strings(ks)
	return &Monitor{jobs: jobs, kinds: ks, settleErrors: map[string]int64{}, llm: newLLMMetrics(), outcomes: outcomes{
		results: map[[3]string]int64{}, denied: map[[2]string]int64{}, memoryLines: map[[3]string]int64{},
		fallbacks: map[string]int64{}, reviews: map[[2]string]int64{}, lastSuccess: map[[2]string]int64{},
	}}
}

// SetLogger sets the logger for per-call LLM records.
func (m *Monitor) SetLogger(log *slog.Logger) { m.log.Store(log) }

func (m *Monitor) logger() *slog.Logger { return m.log.Load() }

// Options are the hot-reloadable observability settings.
type Options struct {
	Endpoint      string  // OTLP/HTTP traces; empty disables export.
	SampleRatio   float64 // Fraction of root traces (jobs) sampled, 0..1.
	LogStreamTail bool    // Log the tail of failed model output (user content).
}

// Kinds returns the job kinds this monitor tracks.
func (m *Monitor) Kinds() []string { return m.kinds }

// OnClaim records a claim attempt result: "claimed", "empty", or "error".
func (m *Monitor) OnClaim(result string) {
	switch result {
	case "claimed":
		m.claims.claimed.Add(1)
		m.claims.lastTs.Store(time.Now().Unix())
	case "empty":
		m.claims.empty.Add(1)
	default:
		m.claims.errors.Add(1)
	}
}

// OnSettleError records a failed settlement write for the given op
// ("complete", "retry", "fail").
func (m *Monitor) OnSettleError(op string) {
	m.settleMu.Lock()
	m.settleErrors[op]++
	m.settleMu.Unlock()
}

// failureClasses bounds the label set; classes outside it count as "other".
var failureClasses = map[string]bool{"llm_timeout": true, "llm_429": true, "llm_http_5xx": true, "llm_http_4xx": true, "llm_network": true, "llm_truncated": true, "llm_invalid": true, "llm_budget": true, "embedding_timeout": true, "embedding_failed": true, "mcp_timeout": true, "mcp_failed": true, "quota": true, "budget": true, "panic": true, "job_timeout": true, "canceled": true, "lease_lost": true, "handler_error": true}

func (m *Monitor) Configure(ctx context.Context, opts Options) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logTail.Store(opts.LogStreamTail)
	m.handlerOnce.Do(func() { otel.SetErrorHandler(otel.ErrorHandlerFunc(m.otelError)) })
	// W3C trace context goes out on LLM and MCP requests, so a gateway that
	// traces into the same backend joins the job's trace.
	otel.SetTextMapPropagator(propagation.TraceContext{})
	endpoint, ratio := opts.Endpoint, opts.SampleRatio
	if m.provider != nil && m.endpoint == endpoint && m.ratio == ratio {
		return nil
	}
	options := []sdktrace.TracerProviderOption{sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "tgaia")))}
	if endpoint != "" {
		exporter, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(endpoint), otlptracehttp.WithTimeout(5*time.Second))
		if err != nil {
			return errors.New("OTLP initialization failed")
		}
		options = append(options, sdktrace.WithBatcher(exporter), sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))))
	} else {
		options = append(options, sdktrace.WithSampler(sdktrace.NeverSample()))
	}
	previous := m.provider
	m.provider = sdktrace.NewTracerProvider(options...)
	m.endpoint, m.ratio = endpoint, ratio
	otel.SetTracerProvider(m.provider)
	if previous != nil {
		// #nosec G118 -- exporter shutdown must outlive the configuration request
		// that replaced it; a bounded independent context prevents a leak.
		go func() {
			ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			_ = previous.Shutdown(ctx)
		}()
	}
	return nil
}

// otelError counts SDK errors (export failures, dropped spans) and logs at
// most one per minute; without it a broken exporter looks like "no traces".
func (m *Monitor) otelError(err error) {
	m.otelErrors.Add(1)
	now := time.Now().Unix()
	last := m.otelLogged.Load()
	if now-last < 60 || !m.otelLogged.CompareAndSwap(last, now) {
		return
	}
	if log := m.logger(); log != nil && err != nil {
		// SDK errors carry endpoints and HTTP statuses, never span content.
		log.Warn("opentelemetry error", "error", err.Error(), "errors_total", m.otelErrors.Load())
	}
}

func (m *Monitor) Close() {
	m.mu.Lock()
	p := m.provider
	m.mu.Unlock()
	if p != nil {
		ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = p.Shutdown(ctx)
	}
}
func (m *Monitor) Handle(ctx context.Context, j queue.Job, h queue.Handler) error {
	meas := m.jobs[j.Kind]
	if meas == nil {
		return h(ctx, j)
	}
	start := time.Now()
	meas.inflight.Add(1)
	ctx, span := otel.Tracer("tgaia/worker").Start(ctx, "job."+j.Kind)
	defer span.End()
	span.SetAttributes(attribute.Int64("tgaia.job.id", j.ID), attribute.Int("tgaia.job.attempt", j.Attempt), attribute.Int64("tgaia.chat.id", j.Scope.ChatID), attribute.Int64("tgaia.bot.id", j.Scope.BotID))
	ctx, jm := WithJobMetrics(ctx)
	defer func() {
		if jm.Bot != "" {
			span.SetAttributes(attribute.String("tgaia.bot", jm.Bot))
		}
	}()
	defer func() {
		meas.inflight.Add(-1)
		meas.count.Add(1)
		meas.nanos.Add(time.Since(start).Nanoseconds())
		meas.rounds.Add(jm.Rounds)
		meas.denied.Add(jm.DeniedCalls)
		if jm.Terminal != "" {
			meas.mu.Lock()
			meas.terminals[jm.Terminal]++
			meas.mu.Unlock()
		}
	}()
	err := h(ctx, j)
	m.record(j, jm, err)
	if err != nil {
		meas.failures.Add(1)
		class, terminal := queue.Classify(err)
		if !failureClasses[class] {
			class = "other"
		}
		meas.mu.Lock()
		meas.classes[class]++
		meas.mu.Unlock()
		// Class, phase and detail are code-built and safe; the error text is not.
		description := "handler failed: " + class
		if phase := queue.Phase(err); phase != "" {
			description += " phase=" + phase
		}
		if detail := queue.Detail(err); detail != "" {
			description += " detail=" + detail
		}
		span.SetStatus(codes.Error, description)
		span.SetAttributes(attribute.String("failure.class", class), attribute.Bool("failure.terminal", terminal), attribute.String("failure.phase", queue.Phase(err)))
		span.AddEvent("tgaia.job.failed", trace.WithAttributes(attribute.String("error.type", class), attribute.String("failure.phase", queue.Phase(err)), attribute.String("failure.detail", queue.Detail(err)), attribute.Int("tgaia.job.attempt", j.Attempt), attribute.Int64("tgaia.elapsed_ms", time.Since(start).Milliseconds())))
	}
	return err
}

// record folds one job's labelled outcomes into the counters. status is the
// handler result: completed, retry (will run again) or dead (retired).
func (m *Monitor) record(j queue.Job, jm *JobMetrics, err error) {
	bot := jm.Bot
	if bot == "" {
		bot = "none"
	}
	status := "completed"
	if err != nil {
		status = "retry"
		if _, terminal := queue.Classify(err); terminal || j.Exhausted() {
			status = "dead"
		}
	}
	o := &m.outcomes
	o.mu.Lock()
	defer o.mu.Unlock()
	o.results[[3]string{j.Kind, bot, status}]++
	for reason, n := range jm.Denied {
		o.denied[[2]string{j.Kind, bounded(reason, deniedReasons)}] += n
	}
	for key, n := range jm.MemoryLines {
		o.memoryLines[[3]string{bot, key[0], key[1]}] += n
	}
	for reason, n := range jm.Fallbacks {
		o.fallbacks[bounded(reason, map[string]bool{"prose": true, "invalid_args": true, "unknown_tool": true})] += n
	}
	if jm.Review != "" {
		o.reviews[[2]string{bot, bounded(jm.Review, map[string]bool{"enqueued": true, "deduped": true, "skipped": true, "failed": true})}]++
	}
	if err == nil {
		now := time.Now().Unix()
		for _, what := range jm.Success {
			o.lastSuccess[[2]string{what, bot}] = now
		}
	}
}

func sortedKeys[K comparable, V any](m map[K]V, less func(a, b K) bool) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return less(keys[i], keys[j]) })
	return keys
}

func (m *Monitor) writeOutcomes(w http.ResponseWriter) {
	o := &m.outcomes
	o.mu.Lock()
	defer o.mu.Unlock()
	less3 := func(a, b [3]string) bool { return a[0]+"\x00"+a[1]+"\x00"+a[2] < b[0]+"\x00"+b[1]+"\x00"+b[2] }
	less2 := func(a, b [2]string) bool { return a[0]+"\x00"+a[1] < b[0]+"\x00"+b[1] }
	fmt.Fprintln(w, "# TYPE tgaia_job_results_total counter")
	for _, k := range sortedKeys(o.results, less3) {
		fmt.Fprintf(w, "tgaia_job_results_total{kind=%q,bot=%q,status=%q} %d\n", k[0], k[1], k[2], o.results[k])
	}
	fmt.Fprintln(w, "# TYPE tgaia_tool_denied_total counter")
	for _, k := range sortedKeys(o.denied, less2) {
		fmt.Fprintf(w, "tgaia_tool_denied_total{kind=%q,reason=%q} %d\n", k[0], k[1], o.denied[k])
	}
	fmt.Fprintln(w, "# TYPE tgaia_memory_lines_written_total counter")
	for _, k := range sortedKeys(o.memoryLines, less3) {
		fmt.Fprintf(w, "tgaia_memory_lines_written_total{bot=%q,kind=%q,source=%q} %d\n", k[0], k[1], k[2], o.memoryLines[k])
	}
	fmt.Fprintln(w, "# TYPE tgaia_compaction_fallback_total counter")
	for _, k := range sortedKeys(o.fallbacks, func(a, b string) bool { return a < b }) {
		fmt.Fprintf(w, "tgaia_compaction_fallback_total{reason=%q} %d\n", k, o.fallbacks[k])
	}
	fmt.Fprintln(w, "# TYPE tgaia_behavior_review_enqueued_total counter")
	for _, k := range sortedKeys(o.reviews, less2) {
		fmt.Fprintf(w, "tgaia_behavior_review_enqueued_total{bot=%q,result=%q} %d\n", k[0], k[1], o.reviews[k])
	}
	for _, what := range []string{"memory_compaction", "behavior_review"} {
		name := "tgaia_" + what + "_last_success_timestamp_seconds"
		fmt.Fprintf(w, "# TYPE %s gauge\n", name)
		for _, k := range sortedKeys(o.lastSuccess, less2) {
			if k[0] == what {
				fmt.Fprintf(w, "%s{bot=%q} %d\n", name, k[1], o.lastSuccess[k])
			}
		}
	}
}

func (m *Monitor) Metrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintln(w, "# TYPE tgaia_worker_running gauge")
	running := 0
	if m.WorkerRunning.Load() {
		running = 1
	}
	fmt.Fprintf(w, "tgaia_worker_running %d\n", running)
	fmt.Fprintln(w, "# TYPE tgaia_worker_kind_info gauge")
	for _, kind := range m.kinds {
		fmt.Fprintf(w, "tgaia_worker_kind_info{kind=%q} 1\n", kind)
	}
	fmt.Fprintln(w, "# TYPE tgaia_queue_claims_total counter")
	fmt.Fprintf(w, "tgaia_queue_claims_total{result=\"claimed\"} %d\ntgaia_queue_claims_total{result=\"empty\"} %d\ntgaia_queue_claims_total{result=\"error\"} %d\n",
		m.claims.claimed.Load(), m.claims.empty.Load(), m.claims.errors.Load())
	if ts := m.claims.lastTs.Load(); ts > 0 {
		fmt.Fprintln(w, "# TYPE tgaia_queue_last_claim_timestamp_seconds gauge")
		fmt.Fprintf(w, "tgaia_queue_last_claim_timestamp_seconds %d\n", ts)
	}
	fmt.Fprintln(w, "# TYPE tgaia_jobs_total counter\n# TYPE tgaia_job_errors_total counter\n# TYPE tgaia_job_duration_seconds_sum counter\n# TYPE tgaia_jobs_inflight gauge\n# TYPE tgaia_job_rounds_total counter\n# TYPE tgaia_job_denied_calls_total counter")
	for _, kind := range m.kinds {
		v := m.jobs[kind]
		fmt.Fprintf(w, "tgaia_jobs_total{kind=%q} %d\ntgaia_job_errors_total{kind=%q} %d\ntgaia_job_duration_seconds_sum{kind=%q} %f\ntgaia_jobs_inflight{kind=%q} %d\ntgaia_job_rounds_total{kind=%q} %d\ntgaia_job_denied_calls_total{kind=%q} %d\n",
			kind, v.count.Load(),
			kind, v.failures.Load(),
			kind, float64(v.nanos.Load())/1e9,
			kind, v.inflight.Load(),
			kind, v.rounds.Load(),
			kind, v.denied.Load(),
		)
	}
	fmt.Fprintln(w, "# TYPE tgaia_queue_failures_total counter")
	firstTerminal := true
	for _, kind := range m.kinds {
		v := m.jobs[kind]
		v.mu.Lock()
		classes := make([]string, 0, len(v.classes))
		for class := range v.classes {
			classes = append(classes, class)
		}
		sort.Strings(classes)
		for _, class := range classes {
			fmt.Fprintf(w, "tgaia_queue_failures_total{kind=%q,class=%q} %d\n", kind, class, v.classes[class])
		}
		terminals := make([]string, 0, len(v.terminals))
		for t := range v.terminals {
			terminals = append(terminals, t)
		}
		sort.Strings(terminals)
		termCounts := make([]int64, len(terminals))
		for i, t := range terminals {
			termCounts[i] = v.terminals[t]
		}
		v.mu.Unlock()
		if len(terminals) > 0 {
			if firstTerminal {
				fmt.Fprintln(w, "# TYPE tgaia_job_terminal_total counter")
				firstTerminal = false
			}
			for i, t := range terminals {
				fmt.Fprintf(w, "tgaia_job_terminal_total{kind=%q,terminal=%q} %d\n", kind, t, termCounts[i])
			}
		}
	}
	m.writeOutcomes(w)
	m.writeLLM(w)
	fmt.Fprintln(w, "# TYPE tgaia_otel_errors_total counter")
	fmt.Fprintf(w, "tgaia_otel_errors_total %d\n", m.otelErrors.Load())
	m.settleMu.Lock()
	ops := make([]string, 0, len(m.settleErrors))
	for op := range m.settleErrors {
		ops = append(ops, op)
	}
	sort.Strings(ops)
	counts := make([]int64, len(ops))
	for i, op := range ops {
		counts[i] = m.settleErrors[op]
	}
	m.settleMu.Unlock()
	if len(ops) > 0 {
		fmt.Fprintln(w, "# TYPE tgaia_queue_settle_errors_total counter")
		for i, op := range ops {
			fmt.Fprintf(w, "tgaia_queue_settle_errors_total{op=%q} %d\n", op, counts[i])
		}
	}
}
