package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/mcpclient"
	"github.com/maniack/tgaia/internal/queue"
	"github.com/maniack/tgaia/internal/telemetry"
)

type ToolProvider interface {
	Open(context.Context, chat.Scope) (mcpclient.Session, error)
}
type toolModel interface {
	CompleteTools(context.Context, []llm.Message, []llm.Tool) (llm.Message, error)
}

// Tool results are part of the tool contract: they report what happened to a
// call, in the same shape as any MCP result.
const uncertainTool = `{"is_error":true,"outcome":"unknown","content":"The tool may have executed; its outcome is unknown and it must not be repeated."}`

const repeatedTool = `{"is_error":true,"content":"Identical repeated call blocked; the earlier result above still applies."}`

const deniedTool = `{"is_error":true,"content":"Tool not offered or arguments invalid."}`

// turn describes one agent run: the model is given messages and tools and
// works until it calls one of the terminal tools. Every behaviour of the bot
// (answering, staying silent, writing memory, describing an image) is such a
// run; they differ only in the data and the tools offered.
type turn struct {
	job      queue.Job
	messages []llm.Message
	actions  []llm.Tool // Tools that do something and return a result.
	terminal []llm.Tool // Tools that end the run; at least one.
	builtin  *builtinTools
	session  mcpclient.Session
	rounds   int
	calls    int
	// checkpoint stores each model turn and tool call durably, so a retried
	// job replays results instead of repeating side effects. Runs without
	// actions have nothing to protect and skip it.
	checkpoint bool
	compaction bool // Reserve the compaction quota instead of the reply quota.
	budget     int  // Output tokens per model call; 0 keeps the client default.
	thinking   *bool
}

// turnResult is the terminal call the model chose. Prose is set instead when
// the model answered in plain text and would not call a terminal tool.
type turnResult struct {
	Name          string
	Arguments     string
	Prose         string
	Confirmations []string
	Rounds        int // Loop iterations entered.
	ToolCalls     int // Total tool call invocations (executed + denied).
	DeniedCalls   int // Calls that did not execute (denied, uncertain-blocked, repeated, schema-invalid).
}

// unfinished returns a terminal llm_invalid failure for runs that end without a
// terminal call. A fresh value is built each time to avoid mutating a shared
// global when WithPhase stamps the phase.
func unfinished(phase string) error {
	return queue.WithPhase(queue.Fail("llm_invalid", true, errors.New("model ended the turn without an answer")), phase)
}

// run executes the agent loop. Mechanics only, no instructions:
//   - every model turn must be a tool call (tool_choice=required);
//   - when the round or call budget is spent, after an unknown outcome, or
//     after two rounds in which nothing executed, only terminal tools are
//     offered, so the model can do nothing but finish;
//   - a turn cut off by the token limit is retried without thinking;
//   - plain text instead of a call is kept as a draft and the model is asked
//     once more with terminal tools only; if it still does not call one, a
//     plain completion over the assembled context is used as the reply, and
//     the text already written only if that completion is blank;
//   - a request stuck in its reasoning is dropped and sent once more.
func (e *Engine) run(ctx context.Context, t turn) (result turnResult, err error) {
	defer func() {
		if class, _ := queue.Classify(err); class == "llm_invalid" && queue.Detail(err) == "" {
			err = queue.WithDetail(err, fmt.Sprintf("no terminal call rounds:%d calls:%d denied:%d", result.Rounds, result.ToolCalls, result.DeniedCalls))
		}
	}()
	model, ok := e.Model.(toolModel)
	if !ok {
		// A model without function calling can only answer in text.
		if err := e.reserveModel(ctx, t.job, t.compaction); err != nil {
			return result, err
		}
		text, err := e.complete(ctx, t, "plain", "", false, t.messages)
		if err != nil {
			return result, err
		}
		if strings.TrimSpace(text) == "" {
			return result, unfinished("")
		}
		result.Prose = strings.TrimSpace(text)
		return result, nil
	}
	terminalNames := map[string]bool{}
	for _, tool := range t.terminal {
		terminalNames[tool.Function.Name] = true
	}
	input := append([]llm.Message(nil), t.messages...)
	calls, idle := 0, 0
	denied := 0
	defer func() { result.ToolCalls = calls; result.DeniedCalls = denied }()
	uncertain, forced, noThinking := false, false, false
	wasFinal := false // terminal-only offering already logged
	ranAny := false   // at least one tool actually executed (ran=true)
	draft := ""
	retry := "" // Why the next model turn repeats an earlier one; see llm.WithReason.
	last := ""  // Previous call signature; models sometimes loop on one call.
	for round := 0; ; round++ {
		result.Rounds = round + 1
		if round >= t.rounds+3 {
			if !ranAny {
				// The model never called any tool; there is no assembled context
				// worth completing over. Surface the failure.
				e.branch(ctx, t, round, "rounds_exhausted", "ran_any", false)
				return result, unfinished(fmt.Sprintf("tool_turn:%d", round))
			}
			e.branch(ctx, t, round, "fallback_complete", "reason", "rounds_exhausted", "draft", draft != "")
			// The provider keeps ignoring tool_choice after real tool use.
			// Fall back to a plain completion over the assembled input. The draft
			// (if any) is a working note, not an answer — complete over the full
			// context instead so the model can write a proper reply.
			if err := e.reserveModel(ctx, t.job, t.compaction); err != nil {
				return result, queue.WithPhase(err, fmt.Sprintf("tool_turn:%d", round))
			}
			text, err := e.complete(ctx, t, fmt.Sprintf("fallback_complete:%d", round), "rounds_exhausted", noThinking, input)
			if err != nil {
				return result, queue.WithPhase(err, fmt.Sprintf("tool_turn:%d", round))
			}
			if result.Prose = e.proseOr(ctx, t, round, text, draft); result.Prose == "" {
				return result, unfinished(fmt.Sprintf("tool_turn:%d", round))
			}
			return result, nil
		}
		final := forced || len(t.actions) == 0 || round >= t.rounds-1 || calls >= t.calls || uncertain
		if final && len(t.actions) > 0 && !wasFinal {
			wasFinal = true
			reason := "rounds"
			switch {
			case forced:
				reason = "forced"
			case uncertain:
				reason = "uncertain"
			case calls >= t.calls:
				reason = "calls"
			}
			e.branch(ctx, t, round, "terminal_only", "reason", reason, "calls", calls, "denied", denied)
		}
		offered := t.terminal
		if !final {
			offered = append(append([]llm.Tool(nil), t.actions...), t.terminal...)
		}
		key := fmt.Sprintf("turn:%d", round)
		phase := fmt.Sprintf("tool_turn:%d", round)
		var message llm.Message
		saved := ""
		if t.checkpoint {
			if err := e.DB.Agent().CheckActions(ctx, t.job.Scope, t.job.ActorUserID); err != nil && len(t.actions) > 0 {
				return result, err
			}
			step, err := e.DB.Agent().ToolStep(ctx, t.job.ID, key)
			if err != nil {
				return result, err
			}
			saved = step.Result
		}
		if saved != "" {
			e.branch(ctx, t, round, "replay_turn")
			if json.Unmarshal([]byte(saved), &message) != nil {
				return result, errors.New("invalid saved tool turn")
			}
		} else {
			if err := e.reserveModel(ctx, t.job, t.compaction); err != nil {
				return result, queue.WithPhase(err, phase)
			}
			var err error
			callNoThinking := noThinking
			message, err = e.completeTools(ctx, model, t, key, retry, callNoThinking, input, offered)
			if truncated(err) && !noThinking {
				// Reasoning ate the output budget; a call needs far less.
				e.branch(ctx, t, round, "truncated_retry_nothink")
				noThinking = true
				if err = e.reserveModel(ctx, t.job, t.compaction); err != nil {
					return result, queue.WithPhase(err, phase)
				}
				message, err = e.completeTools(ctx, model, t, fmt.Sprintf("turn_nothink:%d", round), "truncated_retry_nothink", true, input, offered)
			}
			if truncated(err) && !final {
				e.branch(ctx, t, round, "truncated_forced")
				forced, retry = true, "truncated_forced"
				continue
			}
			if class, _ := queue.Classify(err); draft != "" && (class == "llm_invalid" || truncated(err)) {
				// The terminal-only retry failed: fall back to a plain completion over
				// the full assembled context so the user gets a proper answer rather
				// than the raw working note.
				e.branch(ctx, t, round, "fallback_complete", "reason", "forced_turn_failed", "class", class)
				if ferr := e.reserveModel(ctx, t.job, t.compaction); ferr != nil {
					return result, queue.WithPhase(ferr, phase)
				}
				text, ferr := e.complete(ctx, t, fmt.Sprintf("fallback_complete:%d", round), "forced_turn_failed", true, input)
				if ferr != nil {
					return result, queue.WithPhase(err, phase)
				}
				if result.Prose = e.proseOr(ctx, t, round, text, draft); result.Prose == "" {
					return result, queue.WithPhase(err, phase)
				}
				return result, nil
			}
			if err != nil {
				return result, queue.WithPhase(err, phase)
			}
			if t.checkpoint {
				data, err := json.Marshal(message)
				if err != nil {
					return result, errors.New("invalid tool planning response")
				}
				if err = e.DB.Agent().SaveToolTurn(ctx, t.job, key, string(data)); err != nil {
					return result, err
				}
			}
		}
		if len(message.ToolCalls) == 0 {
			text := strings.TrimSpace(message.Content)
			if draft == "" && text != "" {
				if !ranAny {
					// No tools executed yet: this is the answer, not a working note.
					e.branch(ctx, t, round, "prose_answer", "content_bytes", len(text))
					result.Prose = text
					return result, nil
				}
				e.branch(ctx, t, round, "prose_draft_forced", "content_bytes", len(text))
				draft = text
				// Working note after tool use: ask once more with terminal tools only.
				input = append(input, llm.Message{Role: "assistant", Content: text})
				forced, retry = true, "prose_instead_of_terminal"
				continue
			}
			if draft == "" {
				draft = text
			}
			if draft == "" {
				e.branch(ctx, t, round, "empty_turn")
				return result, unfinished(phase)
			}
			if text != "" {
				// The forced turn answered in prose; that answer is not delivered.
				e.discarded(ctx, t, round, key, len(text), t.checkpoint)
			}
			e.branch(ctx, t, round, "fallback_complete", "reason", "prose_after_forced", "content_bytes", len(text))
			// draft is a working note, not a user-facing answer. Run a plain
			// completion over the assembled context so the model writes a proper
			// reply. What it wrote so far is only delivered if that completion
			// comes back blank; the forced turn's text is preferred, since by
			// then the model had been told to finish.
			if err := e.reserveModel(ctx, t.job, t.compaction); err != nil {
				return result, queue.WithPhase(err, phase)
			}
			text2, err := e.complete(ctx, t, fmt.Sprintf("fallback_complete:%d", round), "prose_after_forced", true, input)
			if err != nil {
				return result, queue.WithPhase(err, phase)
			}
			written := text
			if blankAnswer(written) {
				written = draft
			}
			if result.Prose = e.proseOr(ctx, t, round, text2, written); result.Prose == "" {
				return result, unfinished(phase)
			}
			return result, nil
		}
		for _, call := range message.ToolCalls {
			if terminalNames[call.Function.Name] && slices.ContainsFunc(offered, func(tool llm.Tool) bool { return tool.Function.Name == call.Function.Name }) {
				e.branch(ctx, t, round, "terminal_call", "tool", call.Function.Name, "calls", calls, "denied", denied)
				result.Name, result.Arguments = call.Function.Name, call.Function.Arguments
				return result, nil
			}
		}
		if len(message.ToolCalls) > max(t.calls-calls, 1) {
			message.ToolCalls = message.ToolCalls[:max(t.calls-calls, 1)]
		}
		message.Content = clipNote(message.Content)
		input = append(input, message)
		executed := false
		for i, call := range message.ToolCalls {
			calls++
			output, ran, err := e.execute(ctx, t, fmt.Sprintf("call:%d:%d", round, i), call, final, uncertain, last)
			if err != nil {
				return result, err
			}
			if !ran {
				denied++
			}
			executed = executed || ran
			ranAny = ranAny || ran
			last = call.Function.Name + ":" + call.Function.Arguments
			if output == uncertainTool {
				uncertain = true
			}
			if c := confirmationOf(output); c != "" && t.builtin != nil && t.builtin.handles(call.Function.Name) {
				result.Confirmations = append(result.Confirmations, c)
			}
			// Preserve call/result pairing while keeping room for the answer.
			// The full bounded result remains in the durable checkpoint.
			size := 0
			for _, m := range input {
				data, _ := json.Marshal(m)
				size += len(data)
			}
			if size+len(output) > e.Config.Limit("tool_context_bytes") {
				output = `{"is_error":true,"content":"Tool completed; result omitted because the conversation budget is exhausted."}`
			}
			input = append(input, llm.Message{Role: "tool", ToolCallID: call.ID, Content: output})
		}
		if executed {
			idle = 0
		} else if idle++; idle >= 2 && !forced {
			e.branch(ctx, t, round, "idle_forced", "denied", denied)
			forced, retry = true, "forced_terminal_only"
		}
	}
}

// execute runs one action call with its durable intent record. ran reports
// that the call actually reached a tool (or replayed a recorded result).
func (e *Engine) execute(ctx context.Context, t turn, key string, call llm.ToolCall, final, uncertain bool, last string) (output string, ran bool, err error) {
	name := call.Function.Name
	local := t.builtin != nil && t.builtin.handles(name)
	ctx, span := otel.Tracer("tgaia").Start(ctx, "execute_tool "+name)
	outcome := "executed"
	start := time.Now()
	defer func() {
		span.SetAttributes(attribute.String("gen_ai.operation.name", "execute_tool"), attribute.String("gen_ai.tool.name", name), attribute.String("gen_ai.tool.call.id", call.ID), attribute.String("tgaia.tool.step", key), attribute.Bool("tgaia.tool.local", local), attribute.Bool("tgaia.tool.ran", ran), attribute.String("tgaia.tool.outcome", outcome), attribute.Int("tgaia.tool.result_bytes", len(output)), attribute.Int64("tgaia.job.id", t.job.ID))
		if err != nil {
			span.SetStatus(codes.Error, "tool step failed")
		}
		span.End()
		if !ran || outcome != "executed" {
			return
		}
		e.log().InfoContext(ctx, "tool call", "job_id", t.job.ID, "attempt", t.job.Attempt, "step", key, "tool", name, "local", local, "result_bytes", len(output), "is_error", failedResult(output), "duration_ms", time.Since(start).Milliseconds())
	}()
	deny := func(reason string, attrs ...any) {
		outcome = "denied:" + reason
		e.log().WarnContext(ctx, "tool denied", append([]any{"tool", name, "reason", reason, "job_id", t.job.ID, "attempt", t.job.Attempt, "step", key}, attrs...)...)
		span.AddEvent("tgaia.tool_denied", trace.WithAttributes(attribute.String("tgaia.reason", reason)))
		if jm := telemetry.JobMetricsFromContext(ctx); jm != nil {
			jm.CountDenied(reason)
		}
	}
	terminalNames := make([]string, len(t.terminal))
	for i, tool := range t.terminal {
		terminalNames[i] = tool.Function.Name
	}
	onlyTerminal := func(why string) string {
		msg, _ := json.Marshal(map[string]any{
			"is_error": true,
			"content":  fmt.Sprintf("%s Only these tools are available now: %s. Call one of them.", why, strings.Join(terminalNames, ", ")),
		})
		return string(msg)
	}
	offeredAction := slices.ContainsFunc(t.actions, func(tool llm.Tool) bool { return tool.Function.Name == name })
	if final || !offeredAction {
		if replacement, ok := retiredTools[name]; ok {
			deny("retired")
			msg, _ := json.Marshal(map[string]any{"is_error": true, "content": fmt.Sprintf("Tool %s no longer exists; use %s.", name, replacement)})
			return string(msg), false, nil
		}
		if !offeredAction {
			// A real tool this turn does not offer, or a name that exists
			// nowhere (often an event type or a made-up tool). Either way, name
			// the tools that can end the turn.
			if e.knownTool(t, name) {
				deny("not_offered")
				return onlyTerminal(fmt.Sprintf("Tool not offered: %s is not available in this turn.", name)), false, nil
			}
			deny("unknown_tool")
			return onlyTerminal(fmt.Sprintf("Tool %s does not exist.", name)), false, nil
		}
		deny("budget_spent")
		return onlyTerminal("Tool budget is spent."), false, nil
	}
	if err := e.DB.Agent().CheckActions(ctx, t.job.Scope, t.job.ActorUserID); err != nil {
		return "", false, err
	}
	encoded, _ := json.Marshal(call)
	previous, err := e.DB.Agent().ToolStep(ctx, t.job.ID, key)
	if err != nil {
		return "", false, err
	}
	switch {
	case previous.State != "" && previous.Request != string(encoded):
		return "", false, errors.New("tool intent mismatch")
	case previous.State == "completed" || previous.State == "uncertain":
		outcome = "replayed:" + previous.State
		return previous.Result, true, nil
	case previous.State == "started" && (!local || t.builtin.mutates(name)):
		outcome = "recovered_uncertain"
		e.log().WarnContext(ctx, "tool intent recovered as uncertain", "tool", name, "job_id", t.job.ID, "attempt", t.job.Attempt, "step", key)
		if err := e.DB.Agent().FinishTool(ctx, t.job, key, "uncertain", uncertainTool); err != nil {
			return "", false, err
		}
		return uncertainTool, true, nil
	case name+":"+call.Function.Arguments == last:
		deny("repeated")
		return repeatedTool, false, nil
	case !local && t.session == nil:
		deny("no_session")
		return deniedTool, false, nil
	case uncertain:
		deny("after_uncertain")
		return `{"is_error":true,"content":"Not executed: an earlier call has an unknown outcome."}`, false, nil
	}
	if !local {
		if err := t.session.Validate(name, call.Function.Arguments); err != nil {
			// Validation messages are fixed strings built by the validator.
			deny("schema_invalid", "error", err.Error())
			msg, _ := json.Marshal(map[string]any{"is_error": true, "content": "Arguments do not match the tool schema: " + err.Error()})
			return string(msg), false, nil
		}
	}
	if previous.State != "started" {
		fresh, err := e.DB.Agent().StartTool(ctx, t.job, key, string(encoded))
		if err != nil {
			return "", false, err
		}
		if !fresh {
			return "", false, errors.New("tool intent already exists")
		}
	}
	if local {
		output, err = t.builtin.call(ctx, key, name, call.Function.Arguments)
	} else {
		output, err = t.session.Call(ctx, name, call.Function.Arguments)
	}
	state := "completed"
	if err != nil {
		outcome = "failed"
		e.log().WarnContext(ctx, "tool failed", "tool", name, "job_id", t.job.ID, "attempt", t.job.Attempt, "step", key, "duration_ms", time.Since(start).Milliseconds(), slog.String("error", err.Error()))
		if local && !t.builtin.mutates(name) {
			// A failed read has no side effect; report it instead of fencing.
			output = toolError("The tool failed; its data is unavailable.")
		} else {
			output, state = uncertainTool, "uncertain"
		}
	}
	// A cancelled attempt leaves a started intent. Its next owner marks it
	// uncertain rather than repeating the external call.
	if err := e.DB.Agent().FinishTool(context.WithoutCancel(ctx), t.job, key, state, output); err != nil {
		return "", false, err
	}
	return output, true, nil
}

// knownTool reports whether name is a tool the platform has at all: a
// built-in or one of the run's MCP session tools.
func (e *Engine) knownTool(t turn, name string) bool {
	if (&builtinTools{}).handles(name) {
		return true
	}
	return t.session != nil && slices.ContainsFunc(t.session.Tools(), func(tool llm.Tool) bool { return tool.Function.Name == name })
}

func (e *Engine) callContext(ctx context.Context, t turn, noThinking bool) context.Context {
	if t.budget > 0 {
		ctx = llm.WithOutputBudget(ctx, t.budget)
	}
	if noThinking {
		ctx = llm.WithThinking(ctx, false)
	} else if t.thinking != nil {
		ctx = llm.WithThinking(ctx, *t.thinking)
	}
	return llm.WithToolChoice(ctx, "required")
}

// noteLimit bounds free text the model writes next to an action call. That
// text is working notes; the answer is the argument of the terminal call.
const noteLimit = 300

func clipNote(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= noteLimit {
		return text
	}
	runes := []rune(text)
	if len(runes) > noteLimit {
		runes = runes[:noteLimit]
	}
	return string(runes) + "…"
}

func truncated(err error) bool {
	class, _ := queue.Classify(err)
	return class == llm.ClassTruncated
}

func failedResult(output string) bool {
	var r struct {
		IsError bool `json:"is_error"`
	}
	return json.Unmarshal([]byte(output), &r) == nil && r.IsError
}

func confirmationOf(output string) string {
	var r struct {
		IsError bool `json:"is_error"`
		Content struct {
			Created *taskView `json:"created"`
			Updated *taskView `json:"updated"`
		} `json:"content"`
	}
	if json.Unmarshal([]byte(output), &r) != nil || r.IsError {
		return ""
	}
	if r.Content.Created != nil {
		return r.Content.Created.Confirmation
	}
	if r.Content.Updated != nil {
		return r.Content.Updated.Confirmation
	}
	return ""
}
