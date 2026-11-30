package service

import (
	"context"
	"encoding/json"
	"fmt"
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
