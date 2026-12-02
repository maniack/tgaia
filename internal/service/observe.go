package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/queue"
)

// branch logs which path the agent loop took. Only names and counters are
// logged, never model or user text.
func (e *Engine) branch(ctx context.Context, t turn, round int, name string, attrs ...any) {
	base := []any{"job_id", t.job.ID, "attempt", t.job.Attempt, "kind", t.job.Kind, "round", round, "branch", name}
	e.log().InfoContext(ctx, "agent branch", append(base, attrs...)...)
}

// discarded records that the engine threw away a user-facing answer the
// model wrote in plain text, as a log line and an event on the job span.
func (e *Engine) discarded(ctx context.Context, t turn, round int, step string, size int, checkpointed bool) {
	e.branch(ctx, t, round, "answer_discarded", "step", step, "content_bytes", size, "checkpointed", checkpointed)
	trace.SpanFromContext(ctx).AddEvent("tgaia.answer_discarded", trace.WithAttributes(attribute.String("tgaia.step", step), attribute.Int("tgaia.content_bytes", size), attribute.Bool("tgaia.checkpointed", checkpointed), attribute.Int("tgaia.job.attempt", t.job.Attempt)))
}

// abortedTurn is the diagnostic record of a model call that failed after it
// started producing output, or was cut off by a timeout.
type abortedTurn struct {
	Status           string `json:"status"` // Always "aborted".
	Step             string `json:"step"`
	Class            string `json:"class"`
	AbortCause       string `json:"abort_cause,omitempty"`
	FinishReason     string `json:"finish_reason,omitempty"`
	CompletionTokens int    `json:"completion_tokens,omitempty"`
	ContentBytes     int    `json:"content_bytes"`
	ReasoningBytes   int    `json:"reasoning_bytes"`
	Content          string `json:"content_tail,omitempty"`
	Reasoning        string `json:"reasoning_tail,omitempty"`
}

// recordAborted stores what a failed model call produced, so the job shows
// where it got stuck. Best effort: a failure here never changes the outcome.
func (e *Engine) recordAborted(ctx context.Context, t turn, step string, err error) {
	partial, ok := llm.PartialOf(err)
	if !ok || e.DB == nil || t.job.ID == 0 {
		return
	}
	class, _ := queue.Classify(err)
	data, merr := json.Marshal(abortedTurn{Status: "aborted", Step: step, Class: class, AbortCause: partial.AbortCause, FinishReason: partial.FinishReason, CompletionTokens: partial.CompletionTokens, ContentBytes: partial.ContentBytes, ReasoningBytes: partial.ReasoningBytes, Content: partial.Content, Reasoning: partial.Reasoning})
	if merr != nil {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	key := fmt.Sprintf("aborted:%s:a%d", step, t.job.Attempt)
	if serr := e.DB.Agent().SaveAbortedTurn(saveCtx, t.job, key, string(data)); serr != nil {
		e.log().WarnContext(ctx, "saving aborted turn failed", "job_id", t.job.ID, "step", key)
	}
}

// complete is a plain completion labelled for observation.
func (e *Engine) complete(ctx context.Context, t turn, step, reason string, noThinking bool, input []llm.Message) (string, error) {
	text, err := e.Model.Complete(llm.WithReason(llm.WithStep(e.callContext(ctx, t, noThinking), step), reason), input)
	if err != nil {
		e.recordAborted(ctx, t, step, err)
	}
	return text, err
}

// completeTools is a tool-calling request labelled for observation.
func (e *Engine) completeTools(ctx context.Context, model toolModel, t turn, step, reason string, noThinking bool, input []llm.Message, offered []llm.Tool) (llm.Message, error) {
	message, err := model.CompleteTools(llm.WithReason(llm.WithStep(e.callContext(ctx, t, noThinking), step), reason), input, offered)
	if err != nil {
		e.recordAborted(ctx, t, step, err)
	}
	return message, err
}

// safeDetail reduces a code-built message (a JSON decoder error, a validator
// message) to the characters queue.WithDetail accepts, so it is kept rather
// than silently dropped.
func safeDetail(text string) string {
	var b strings.Builder
	for _, r := range text {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("_.:/ -", r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if len(out) > 160 {
		out = out[:160]
	}
	return out
}

// rejectedCall is the diagnostic record of a terminal call whose arguments
// could not be used: what was wrong and the head of what the model sent.
type rejectedCall struct {
	Status    string `json:"status"` // Always "rejected".
	Tool      string `json:"tool"`
	Reason    string `json:"reason"`
	Error     string `json:"error"`
	Arguments string `json:"arguments_head,omitempty"`
}

// recordRejected logs a rejected terminal call and stores it with the job's
// tool steps, so the job view shows why the batch was lost. The arguments are
// model output: they go to the log only with observability.log_stream_tail.
func (e *Engine) recordRejected(ctx context.Context, job queue.Job, tool, reason string, err error, args string) {
	attrs := []any{"job_id", job.ID, "attempt", job.Attempt, "kind", job.Kind, "tool", tool, "reason", reason, "error", err.Error(), "arguments_bytes", len(args)}
	if e.Config.LogStreamTail {
		attrs = append(attrs, "arguments_head", argsPreview(args))
	}
	e.log().WarnContext(ctx, "terminal call rejected", attrs...)
	trace.SpanFromContext(ctx).AddEvent("tgaia.terminal_rejected", trace.WithAttributes(attribute.String("gen_ai.tool.name", tool), attribute.String("tgaia.reason", reason), attribute.String("error.message", safeDetail(err.Error())), attribute.Int("tgaia.arguments_bytes", len(args))))
	if e.DB == nil || job.ID == 0 {
		return
	}
	data, merr := json.Marshal(rejectedCall{Status: "rejected", Tool: tool, Reason: reason, Error: err.Error(), Arguments: argsPreview(args)})
	if merr != nil {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if serr := e.DB.Agent().SaveAbortedTurn(saveCtx, job, fmt.Sprintf("rejected:%s:a%d", tool, job.Attempt), string(data)); serr != nil {
		e.log().WarnContext(ctx, "saving rejected call failed", "job_id", job.ID)
	}
}
