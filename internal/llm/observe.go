package llm

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/maniack/tgaia/internal/queue"
)

// Call describes one finished chat request: what was asked for, what came
// back and why it ended. It never carries the prompt; Tail is the only piece
// of model output and observers must treat it as user content.
type Call struct {
	Step             string // Caller-assigned label, e.g. "turn:2" or "fallback_complete".
	Reason           string // Why the caller repeated or replaced a turn; "" for a first try.
	Model            string
	ResponseID       string // Provider response id (chatcmpl-…), for correlation with the gateway and server.
	ResponseModel    string
	Messages         int
	InputBytes       int
	OfferedTools     []string
	ToolChoice       string
	Thinking         string // "on", "off" or "" for the provider default.
	Schema           bool   // response_format json_schema was requested.
	MaxTokens        int
	PromptTokens     int
	CompletionTokens int
	ReasoningTokens  int
	CachedTokens     int  // Prompt tokens served from the provider's prefix cache, when reported.
	Usage            bool // The provider reported usage.
	FinishReason     string
	// LimitReached is set when usage shows the whole output budget was used
	// while the provider reported another finish reason; the call is then
	// treated as truncated.
	LimitReached   bool
	ToolCalls      []string // Names only.
	ContentBytes   int
	ReasoningBytes int
	Chunks         int
	Duration       time.Duration
	TTFT           time.Duration // Zero when no token arrived.
	Outcome        string        // "ok" or the failure class.
	AbortCause     string        // "ceiling", "idle", "first_token", "reasoning", "ctx" or "".
	Tail           string        // Last TailRunes of content (or reasoning when content is empty).
}

// TailRunes bounds the model output kept for diagnosis of an aborted call.
const TailRunes = 300

// Observer receives every chat request. BeginLLM is called when the request
// is sent and returns the function that marks it finished; ObserveLLM then
// gets the full record. Implementations must not block: they run on the
// request path.
type Observer interface {
	BeginLLM(context.Context) func()
	ObserveLLM(context.Context, Call)
}

type stepKey struct{}

// WithStep labels the model calls made with ctx for logs, metrics and spans.
func WithStep(ctx context.Context, step string) context.Context {
	return context.WithValue(ctx, stepKey{}, step)
}

// Step returns the label attached by WithStep.
func Step(ctx context.Context) string {
	step, _ := ctx.Value(stepKey{}).(string)
	return step
}

type reasonKey struct{}

// WithReason records why the caller repeats or replaces a model turn, e.g.
// "prose_instead_of_terminal". It must be a short code-built identifier.
func WithReason(ctx context.Context, reason string) context.Context {
	return context.WithValue(ctx, reasonKey{}, reason)
}

// Reason returns the label attached by WithReason.
func Reason(ctx context.Context) string {
	reason, _ := ctx.Value(reasonKey{}).(string)
	return reason
}

// Partial is what a failed call managed to produce before it ended.
type Partial struct {
	AbortCause       string
	FinishReason     string
	CompletionTokens int
	ContentBytes     int
	ReasoningBytes   int
	Content          string // Bounded tail, see PartialRunes.
	Reasoning        string // Bounded tail, see PartialRunes.
}

// PartialRunes bounds each text tail kept on a failed call.
const PartialRunes = 2000

type partialError struct {
	err     error
	partial Partial
}

func (e *partialError) Error() string { return e.err.Error() }
func (e *partialError) Unwrap() error { return e.err }

// WithPartial attaches partial output to err. Models other than Client (and
// tests) use it to report an aborted generation the same way.
func WithPartial(err error, p Partial) error {
	if err == nil {
		return nil
	}
	return &partialError{err: err, partial: p}
}

// PartialOf returns the output a failed call produced before it ended, if any.
func PartialOf(err error) (Partial, bool) {
	var p *partialError
	if errors.As(err, &p) {
		return p.partial, true
	}
	return Partial{}, false
}

// RunawayReasoning reports whether err comes from the limit set with
// WithReasoningLimit.
func RunawayReasoning(err error) bool {
	p, ok := PartialOf(err)
	return ok && p.AbortCause == "reasoning"
}

func tail(text string, runes int) string {
	if utf8.RuneCountInString(text) <= runes {
		return text
	}
	r := []rune(text)
	return string(r[len(r)-runes:])
}

// observe completes the record of one request: it fills the measurements,
// annotates the span, notifies the observer and, for a failed request,
// attaches a safe Detail and the partial output to the returned error.
func (c *Client) observe(ctx context.Context, span trace.Span, call *Call, p *progress, start time.Time, reqCtx context.Context, err error) error {
	defer span.End()
	call.Duration = time.Since(start)
	if !p.first.IsZero() {
		call.TTFT = p.first.Sub(start)
	}
	call.Chunks = p.chunks
	call.FinishReason = p.finish
	call.ContentBytes, call.ReasoningBytes = p.content.Len(), p.reasoning.Len()
	call.ToolCalls = p.calls
	call.ResponseID, call.ResponseModel = p.id, p.model
	if p.usage != nil {
		call.Usage = true
		call.PromptTokens, call.CompletionTokens = p.usage.PromptTokens, p.usage.CompletionTokens
		if d := p.usage.CompletionTokensDetails; d != nil {
			call.ReasoningTokens = d.ReasoningTokens
		}
		if d := p.usage.PromptTokensDetails; d != nil {
			call.CachedTokens = d.CachedTokens
		}
	}
	call.Outcome = "ok"
	if err != nil {
		if reqCtx != nil {
			switch cause := context.Cause(reqCtx); {
			case errors.Is(cause, errCeiling):
				call.AbortCause = "ceiling"
			case errors.Is(cause, errIdle):
				call.AbortCause = "idle"
			case errors.Is(cause, errFirstToken):
				call.AbortCause = "first_token"
			}
		}
		if p.runaway {
			call.AbortCause = "reasoning"
		}
		if call.AbortCause == "" && ctx.Err() != nil {
			call.AbortCause = "ctx"
		}
		var f *queue.Failure
		if !errors.As(err, &f) {
			// Context errors keep their class; the wrapper only carries Detail.
			err = queue.WithPhase(err, "")
		}
		call.Outcome, _ = queue.Classify(err)
		if queue.Detail(err) == "" {
			err = queue.WithDetail(err, c.detail(call))
		}
		text := p.content.String()
		if text == "" {
			text = p.reasoning.String()
		}
		call.Tail = tail(text, TailRunes)
		if call.ContentBytes+call.ReasoningBytes > 0 || call.AbortCause != "" {
			err = &partialError{err: err, partial: Partial{AbortCause: call.AbortCause, FinishReason: call.FinishReason, CompletionTokens: call.CompletionTokens, ContentBytes: call.ContentBytes, ReasoningBytes: call.ReasoningBytes, Content: tail(p.content.String(), PartialRunes), Reasoning: tail(p.reasoning.String(), PartialRunes)}}
		}
	}
	c.annotate(ctx, span, call)
	if c.observer != nil {
		c.observer.ObserveLLM(ctx, *call)
	}
	return err
}

// detail is the safe, code-built diagnostic for a failed request; it must
// match queue's detail pattern.
func (c *Client) detail(call *Call) string {
	d := fmt.Sprintf("step:%s abort:%s finish:%s chunks:%d out_bytes:%d out_tokens:%d dur:%ds", call.Step, call.AbortCause, call.FinishReason, call.Chunks, call.ContentBytes+call.ReasoningBytes, call.CompletionTokens, int(call.Duration.Seconds()))
	if len(d) > 160 {
		d = d[:160]
	}
	return d
}

// annotate records the request on its span following the OpenTelemetry
// GenAI conventions where they exist. Prompt and output text never go here.
func (c *Client) annotate(ctx context.Context, span trace.Span, call *Call) {
	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.request.model", call.Model),
		attribute.Int("gen_ai.request.max_tokens", call.MaxTokens),
		attribute.Float64("gen_ai.request.temperature", 0.2),
		attribute.String("tgaia.step", call.Step),
		attribute.String("tgaia.reason", call.Reason),
		attribute.StringSlice("tgaia.offered_tools", call.OfferedTools),
		attribute.String("tgaia.tool_choice", call.ToolChoice),
		attribute.String("tgaia.thinking", call.Thinking),
		attribute.Bool("tgaia.json_schema", call.Schema),
		attribute.Int("tgaia.messages", call.Messages),
		attribute.Int("tgaia.input_bytes", call.InputBytes),
		attribute.StringSlice("tgaia.tool_calls", call.ToolCalls),
		attribute.Int("tgaia.content_bytes", call.ContentBytes),
		attribute.Int("tgaia.reasoning_bytes", call.ReasoningBytes),
		attribute.Int("tgaia.chunks", call.Chunks),
		attribute.Int64("tgaia.ttft_ms", call.TTFT.Milliseconds()),
		attribute.String("tgaia.outcome", call.Outcome),
		attribute.Bool("tgaia.limit_reached", call.LimitReached),
	}
	if call.ResponseID != "" {
		attrs = append(attrs, attribute.String("gen_ai.response.id", call.ResponseID))
	}
	if call.ResponseModel != "" {
		attrs = append(attrs, attribute.String("gen_ai.response.model", call.ResponseModel))
	}
	if call.FinishReason != "" {
		attrs = append(attrs, attribute.StringSlice("gen_ai.response.finish_reasons", []string{call.FinishReason}))
	}
	if call.Usage {
		attrs = append(attrs, attribute.Int("gen_ai.usage.input_tokens", call.PromptTokens), attribute.Int("gen_ai.usage.output_tokens", call.CompletionTokens), attribute.Int("tgaia.usage.reasoning_tokens", call.ReasoningTokens), attribute.Int("gen_ai.usage.cache_read.input_tokens", call.CachedTokens))
	}
	if call.AbortCause != "" {
		attrs = append(attrs, attribute.String("tgaia.abort_cause", call.AbortCause))
	}
	if job, ok := queue.JobFrom(ctx); ok {
		attrs = append(attrs, attribute.Int64("tgaia.job.id", job.ID), attribute.Int("tgaia.job.attempt", job.Attempt), attribute.String("tgaia.job.kind", job.Kind))
	}
	span.SetAttributes(attrs...)
	if call.Outcome != "ok" {
		span.SetAttributes(attribute.String("error.type", call.Outcome))
		// The event carries what had arrived when the call ended; the status
		// makes the failure visible without reading logs.
		span.AddEvent("tgaia.llm.failed", trace.WithAttributes(
			attribute.String("error.type", call.Outcome),
			attribute.String("tgaia.abort_cause", call.AbortCause),
			attribute.Int64("tgaia.elapsed_ms", call.Duration.Milliseconds()),
			attribute.Int("tgaia.chunks", call.Chunks),
			attribute.Int("tgaia.output_bytes", call.ContentBytes+call.ReasoningBytes),
			attribute.Int("gen_ai.usage.output_tokens", call.CompletionTokens),
		))
		span.SetStatus(codes.Error, call.Outcome)
	}
}
