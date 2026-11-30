package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/mcpclient"
	"github.com/maniack/tgaia/internal/queue"
)

type toolFixture struct {
	calls, plans int
	fail         bool
}

func (f *toolFixture) Open(context.Context, chat.Scope) (mcpclient.Session, error) { return f, nil }
func (f *toolFixture) Tools() []llm.Tool {
	return []llm.Tool{{Type: "function", Function: llm.ToolFunction{Name: "lookup"}}}
}
func (f *toolFixture) Validate(name, args string) error {
	if name != "lookup" {
		return errors.New("denied")
	}
	return nil
}
func (f *toolFixture) Call(context.Context, string, string) (string, error) {
	f.calls++
	if f.fail {
		return "", errors.New("timeout")
	}
	return `{"answer":"fact"}`, nil
}
func (f *toolFixture) Close() {}
func (f *toolFixture) Complete(context.Context, []llm.Message) (string, error) {
	return `{"reply":"answer"}`, nil
}
func (f *toolFixture) CompleteTools(_ context.Context, in []llm.Message, _ []llm.Tool) (llm.Message, error) {
	f.plans++
	if in[len(in)-1].Role == "tool" {
		return call("final", toolReply, `{"text":"answer"}`), nil
	}
	return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Type: "function", Function: llm.ToolFunction{Name: "lookup", Arguments: `{}`}}}}, nil
}

// runTools runs one response loop with the engine's tools, as Respond does.
func runTools(ctx context.Context, e *Engine, job queue.Job, request []llm.Message) (turnResult, error) {
	t := turn{job: job, messages: request, terminal: []llm.Tool{replyTool}, checkpoint: true}
	if err := e.offerActions(ctx, &t, agent.JobPayload{MessageID: 1}, time.Now(), agent.ChatBehavior{}); err != nil {
		return turnResult{}, err
	}
	if t.session != nil {
		defer t.session.Close()
	}
	return e.run(ctx, t)
}

func TestToolCheckpointsSurviveRetry(t *testing.T) {
	for _, fail := range []bool{false, true} {
		e, _, _, scope := engineFixture(t)
		f := &toolFixture{fail: fail}
		e.Tools = f
		e.Model = f
		accept(t, e, scope, 1, "lookup", true)
		job := take(t, e, "respond")
		ctx := context.Background()
		request := []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "lookup"}}
		if _, err := runTools(ctx, e, *job, request); err != nil {
			t.Fatal(err)
		}
		plans := f.plans
		if _, err := runTools(ctx, e, *job, request); err != nil {
			t.Fatal(err)
		}
		if f.calls != 1 || f.plans != plans {
			t.Fatal("retry repeated tool or model turn")
		}
	}
}
func TestStartedToolNeverRepeated(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	f := &toolFixture{}
	e.Tools = f
	e.Model = f
	accept(t, e, scope, 1, "lookup", true)
	job := take(t, e, "respond")
	ctx := context.Background()
	turn := `{"role":"assistant","content":"","tool_calls":[{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{}"}}]}`
	if err := e.DB.Agent().SaveToolTurn(ctx, *job, "turn:0", turn); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Agent().StartTool(ctx, *job, "call:0:0", `{"id":"c1","type":"function","function":{"name":"lookup","arguments":"{}"}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := runTools(ctx, e, *job, []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "lookup"}}); err != nil {
		t.Fatal(err)
	}
	if f.calls != 0 {
		t.Fatal("unknown previous outcome was repeated")
	}
	step, err := e.DB.Agent().ToolStep(ctx, job.ID, "call:0:0")
	if err != nil || step.State != "uncertain" {
		t.Fatal("unknown outcome not recorded")
	}
}

type reactFixture struct {
	calls            []string
	turns            int
	seenSystemPrompt string
}

func (r *reactFixture) Open(context.Context, chat.Scope) (mcpclient.Session, error) { return r, nil }
func (r *reactFixture) Tools() []llm.Tool {
	return []llm.Tool{
		{Type: "function", Function: llm.ToolFunction{Name: "search"}},
		{Type: "function", Function: llm.ToolFunction{Name: "fetch_page"}},
	}
}
func (r *reactFixture) Validate(name, args string) error { return nil }
func (r *reactFixture) Call(_ context.Context, name, args string) (string, error) {
	r.calls = append(r.calls, name+":"+args)
	if name == "search" {
		return `{"results":[{"title":"Golang Concurrency","url":"https://go.dev/doc"}]}`, nil
	}
	if name == "fetch_page" {
		return `{"content":"Full text about goroutines and channels in Go."}`, nil
	}
	return "{}", nil
}
func (r *reactFixture) Close() {}
func (r *reactFixture) Complete(context.Context, []llm.Message) (string, error) {
	return `{"reply":"Complete answer"}`, nil
}
func (r *reactFixture) CompleteTools(_ context.Context, in []llm.Message, _ []llm.Tool) (llm.Message, error) {
	r.turns++
	r.seenSystemPrompt = in[0].Content
	last := in[len(in)-1]
	if last.Role == "user" {
		return llm.Message{
			Role:             "assistant",
			ReasoningContent: "Thought: need to search for Go documentation",
			ToolCalls: []llm.ToolCall{{
				ID:   "c1",
				Type: "function",
				Function: llm.ToolFunction{
					Name:      "search",
					Arguments: `{"query":"golang concurrency"}`,
				},
			}},
		}, nil
	}
	if last.Role == "tool" && last.ToolCallID == "c1" {
		return llm.Message{
			Role:             "assistant",
			ReasoningContent: "Thought: search returned a URL, now need to fetch the full page content for full detail",
			ToolCalls: []llm.ToolCall{{
				ID:   "c2",
				Type: "function",
				Function: llm.ToolFunction{
					Name:      "fetch_page",
					Arguments: `{"url":"https://go.dev/doc"}`,
				},
			}},
		}, nil
	}
	if last.Role == "tool" && last.ToolCallID == "c2" {
		answer := call("c3", toolReply, `{"text":"Goroutines and channels."}`)
		answer.ReasoningContent = "Thought: full page content acquired, sufficient to answer."
		return answer, nil
	}
	return llm.Message{Role: "assistant", Content: "done"}, nil
}

func TestReActThinkingToolLoop(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	f := &reactFixture{}
	e.Tools = f
	e.Model = f
	accept(t, e, scope, 1, "find info about golang", true)
	job := take(t, e, "respond")
	ctx := context.Background()
	request := []llm.Message{{Role: "system", Content: "Be helpful"}, {Role: "user", Content: "find info about golang"}}
	outcome, err := runTools(ctx, e, *job, request)
	if err != nil {
		t.Fatal(err)
	}
	if f.turns != 3 {
		t.Fatalf("expected 3 turns in ReAct loop, got %d", f.turns)
	}
	if len(f.calls) != 2 || f.calls[0] != `search:{"query":"golang concurrency"}` || f.calls[1] != `fetch_page:{"url":"https://go.dev/doc"}` {
		t.Fatalf("expected sequential search and fetch_page calls, got %+v", f.calls)
	}
	if f.seenSystemPrompt != "Be helpful" {
		t.Fatalf("the loop must not add instructions to the bot prompt: %q", f.seenSystemPrompt)
	}
	if reply, err := replyOf(outcome); err != nil || reply.Reply != "Goroutines and channels." {
		t.Fatalf("terminal reply = %+v %v", reply, err)
	}
}

// proseFixture simulates a provider that ignores tool_choice: it calls the
// action tool on the first round, then always returns prose instead of a
// terminal call. Complete returns the proper reply text.
type proseFixture struct {
	turns        int
	completes    int
	workingNote  string
	completeText string
}

func (f *proseFixture) Open(context.Context, chat.Scope) (mcpclient.Session, error) { return f, nil }
func (f *proseFixture) Tools() []llm.Tool {
	return []llm.Tool{{Type: "function", Function: llm.ToolFunction{Name: "search"}}}
}
func (f *proseFixture) Validate(_, _ string) error    { return nil }
func (f *proseFixture) Call(_ context.Context, _, _ string) (string, error) {
	return `{"result":"some data"}`, nil
}
func (f *proseFixture) Close() {}
func (f *proseFixture) Complete(_ context.Context, _ []llm.Message) (string, error) {
	f.completes++
	return f.completeText, nil
}
func (f *proseFixture) CompleteTools(_ context.Context, _ []llm.Message, _ []llm.Tool) (llm.Message, error) {
	f.turns++
	if f.turns == 1 {
		return llm.Message{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1", Type: "function", Function: llm.ToolFunction{Name: "search", Arguments: `{}`}}}}, nil
	}
	return llm.Message{Role: "assistant", Content: f.workingNote}, nil
}

// TestWorkingNoteNotDeliveredAsAnswer verifies R6: when the model calls a tool
// then returns prose (working note) instead of a terminal call, the prose must
// never reach the user. The delivered text must come from Model.Complete over
// the assembled context, not from the working note itself.
func TestWorkingNoteNotDeliveredAsAnswer(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	f := &proseFixture{
		workingNote:  "The search results show something interesting...",
		completeText: "Here is the proper answer.",
	}
	e.Tools = f
	e.Model = f
	accept(t, e, scope, 1, "search something", true)
	job := take(t, e, "respond")
	ctx := context.Background()
	request := []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "search something"}}
	outcome, err := runTools(ctx, e, *job, request)
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Prose == f.workingNote {
		t.Error("working note was delivered as answer; expected text from Model.Complete")
	}
	if outcome.Prose != f.completeText {
		t.Errorf("expected complete answer %q, got %q", f.completeText, outcome.Prose)
	}
	if f.completes == 0 {
		t.Error("Model.Complete was never called; working note may have been delivered instead")
	}
}

type abortingModel struct{ toolFixture }

func (m *abortingModel) CompleteTools(_ context.Context, in []llm.Message, _ []llm.Tool) (llm.Message, error) {
	if in[len(in)-1].Role == "tool" {
		return llm.Message{}, llm.WithPartial(queue.Fail(llm.ClassTimeout, true, errors.New("LLM total timeout")), llm.Partial{AbortCause: "ceiling", ContentBytes: 12, Content: "loop loop lo"})
	}
	return m.toolFixture.CompleteTools(context.Background(), in, nil)
}

func TestAbortedTurnIsRecordedWithoutBreakingReplay(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	m := &abortingModel{}
	e.Tools = &m.toolFixture
	e.Model = m
	accept(t, e, scope, 1, "lookup", true)
	job := take(t, e, "respond")
	ctx := context.Background()
	request := []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "lookup"}}
	_, err := runTools(ctx, e, *job, request)
	if class, _ := queue.Classify(err); class != llm.ClassTimeout || queue.Phase(err) != "tool_turn:1" {
		t.Fatalf("class %q phase %q", class, queue.Phase(err))
	}
	step, err := e.DB.Agent().ToolStep(ctx, job.ID, fmt.Sprintf("aborted:turn:1:a%d", job.Attempt))
	if err != nil || !strings.Contains(step.Result, `"status":"aborted"`) || !strings.Contains(step.Result, `"abort_cause":"ceiling"`) || !strings.Contains(step.Result, `"content_tail":"loop loop lo"`) {
		t.Fatalf("aborted step %+v %v", step, err)
	}
	if turn, _ := e.DB.Agent().ToolStep(ctx, job.ID, "turn:1"); turn.Result != "" {
		t.Fatal("aborted turn was saved as a replayable checkpoint")
	}
}

type proseModel struct {
	toolFixture
	reasons []string
}

func (m *proseModel) CompleteTools(ctx context.Context, in []llm.Message, _ []llm.Tool) (llm.Message, error) {
	m.reasons = append(m.reasons, llm.Reason(ctx))
	if in[len(in)-1].Role == "user" {
		return m.toolFixture.CompleteTools(ctx, in, nil)
	}
	return llm.Message{Role: "assistant", Content: "the answer in prose"}, nil
}
func (m *proseModel) Complete(ctx context.Context, _ []llm.Message) (string, error) {
	m.reasons = append(m.reasons, llm.Reason(ctx))
	return "final", nil
}

func TestDiscardedProseAnswerIsTraced(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	e, _, _, scope := engineFixture(t)
	m := &proseModel{}
	e.Tools = &m.toolFixture
	e.Model = m
	accept(t, e, scope, 1, "lookup", true)
	job := take(t, e, "respond")
	ctx, span := provider.Tracer("test").Start(context.Background(), "job")
	result, err := runTools(ctx, e, *job, []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "lookup"}})
	span.End()
	if err != nil || result.Prose != "final" {
		t.Fatalf("result %+v err %v", result, err)
	}
	if strings.Join(m.reasons, ",") != ",,prose_instead_of_terminal,prose_after_forced" {
		t.Fatalf("reasons %q", m.reasons)
	}
	spans := exporter.GetSpans()
	found := false
	for _, s := range spans {
		for _, ev := range s.Events {
			found = found || (s.Name == "job" && ev.Name == "tgaia.answer_discarded")
		}
	}
	if !found {
		t.Fatal("answer_discarded event missing")
	}
}
