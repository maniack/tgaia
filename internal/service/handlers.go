package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/maniack/tgaia/internal/access"
	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/config"
	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/messages"
	"github.com/maniack/tgaia/internal/queue"
	"github.com/maniack/tgaia/internal/storage"
	"github.com/maniack/tgaia/internal/telemetry"
)

type Model interface {
	Complete(context.Context, []llm.Message) (string, error)
}
type MemoryEmbedder interface {
	Embed(context.Context, string) ([]float32, error)
	Model() string
}
type Sender interface {
	Send(context.Context, int64, string) (int64, time.Time, error)
	Edit(context.Context, int64, int64, string) error
	Delete(context.Context, int64, int64) error
}
type BotIdentity struct {
	Name, Username, Bio, Description, AvatarDescription string
	AvatarPresent                                       bool
	AvatarUniqueID                                      string
	ProfileRefreshedAt                                  time.Time
}
type Engine struct {
	Config             config.App
	Identities         map[int64]BotIdentity
	Now                func() time.Time
	DefaultPromptFile  string
	ReviewerPromptFile string
	Tools              ToolProvider
	DB                 *storage.Database
	Model              Model
	Embedder           MemoryEmbedder
	Bots               map[int64]Sender
	Log                *slog.Logger
}

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.Default()
}

func (e *Engine) botName(botID int64) string {
	for _, b := range e.Config.Bots {
		if b.ID == botID {
			return b.Name
		}
	}
	return ""
}

// labelJob names the bot on the job's metrics, so per-bot series can tell two
// bots in one chat apart.
func (e *Engine) labelJob(ctx context.Context, job queue.Job) {
	if jm := telemetry.JobMetricsFromContext(ctx); jm != nil {
		jm.Bot = e.botName(job.Scope.BotID)
	}
}

func (e *Engine) countFallback(ctx context.Context, reason string) {
	if jm := telemetry.JobMetricsFromContext(ctx); jm != nil {
		jm.CountFallback(reason)
	}
}

func (e *Engine) recordRunMetrics(ctx context.Context, r turnResult) {
	jm := telemetry.JobMetricsFromContext(ctx)
	if jm == nil {
		return
	}
	jm.Rounds = int64(r.Rounds)
	jm.DeniedCalls = int64(r.DeniedCalls)
	terminal := r.Name
	if terminal == "" && r.Prose != "" {
		terminal = "prose"
	}
	jm.Terminal = terminal
}

// Response is the model's final envelope. Everything else the bot does
// (tasks, memory) happens through tools during the tool phase, so the final
// call can only write text.
type Response struct {
	Reply      string          `json:"reply"`
	Skip       bool            `json:"skip,omitempty"`
	UserChoice *UserChoiceArgs `json:"-"` // in-memory only; not stored
}

// storedResult is the durable per-job outcome: the reply plus the scheduler's
// own description of any task created in this job. The footer built from it
// is code-generated, so the user always sees the time that was stored.
type storedResult struct {
	Reply         string   `json:"reply"`
	Skip          bool     `json:"skip,omitempty"`
	UserChoice    bool     `json:"user_choice,omitempty"`
	Confirmations []string `json:"confirmations,omitempty"`
}

// ChoiceSender can send inline-keyboard messages and answer callbacks.
type ChoiceSender interface {
	SendButtons(ctx context.Context, chatID, threadID int64, text string, keyboard [][]agent.InlineButton) (int64, error)
}

func (r storedResult) text() string {
	if len(r.Confirmations) == 0 {
		return r.Reply
	}
	if r.Reply == "" {
		return "⏰ " + strings.Join(r.Confirmations, "\n⏰ ")
	}
	return r.Reply + "\n\n⏰ " + strings.Join(r.Confirmations, "\n⏰ ")
}

// tighter combines two optional caps where zero means "not set".
func tighter(a, b int) int {
	if a == 0 || (b > 0 && b < a) {
		return b
	}
	return a
}

// replyLimit bounds a stored reply. Long answers are delivered as documents, so
// the limit is a safety ceiling rather than a Telegram message size.
const replyLimit = 64000

func (e *Engine) Handlers() map[string]queue.Handler {
	return map[string]queue.Handler{"respond": e.Respond, "compact": e.CompactBackground, "compact_session": e.CompactSession, "review_behavior": e.ReviewBehavior, "message_action": e.MessageAction, "media": e.Describe, "failure_notice": e.FailureNotice}
}

// HandlerKinds returns the canonical set of job kinds this engine handles.
// Use this as the single source of truth wherever a list of kinds is needed
// (e.g. worker registration) so that adding a new handler here is sufficient.
func HandlerKinds() []string { return slices.Sorted(maps.Keys((*Engine)(nil).Handlers())) }

// modelContext renders the reply context. budgets are the total context bytes
// and the long-term memory share of it.
func modelContext(c agent.Context, budgets ...int) string {
	budget, memoryBudget := 100000, 24000
	if len(budgets) > 0 {
		budget = budgets[0]
	}
	if len(budgets) > 1 {
		memoryBudget = budgets[1]
	}
	header := "## Shared knowledge\n" + c.Knowledge + "\n## Saved memories of this chat\n" + explicitMemoryContext(c.ExplicitMemories, 16000) + "\n## Reactions to your messages\n" + reactionContext(c.Reactions, 12000) + "\n## Long-term memory\n" + memoryContext(c, memoryBudget) + "\n## Conversation\n"
	lines := []string{}
	size := len(header)
	for i := len(c.Messages) - 1; i >= 0; i-- {
		m := c.Messages[i]
		line := promptMessage(m)
		if size+len(line) > budget {
			break
		}
		lines = append(lines, line)
		size += len(line)
	}
	var out strings.Builder
	out.WriteString(header)
	for i := len(lines) - 1; i >= 0; i-- {
		out.WriteString(lines[i])
	}
	return out.String()
}

func reactionContext(reactions []agent.MessageReaction, budget int) string {
	var out strings.Builder
	for _, reaction := range reactions {
		actor := reaction.ActorName
		if reaction.ActorUsername != "" {
			if actor != "" {
				actor += " "
			}
			actor += "@" + reaction.ActorUsername
		}
		if actor == "" {
			if reaction.ActorType == "anonymous" {
				actor = "anonymous participants"
			} else {
				actor = fmt.Sprintf("%s:%d", reaction.ActorType, reaction.ActorID)
			}
		}
		if reaction.ActorIsBot {
			actor += " (bot)"
		}
		value := reaction.Value
		if reaction.Type == "custom_emoji" {
			value = "custom_emoji:" + value
		} else if reaction.Type == "paid" && value == "" {
			value = "paid reaction"
		} else if value == "" {
			value = reaction.Type
		}
		line := fmt.Sprintf("[bot_message_id=%d actor=%q reaction=%q count=%d] bot_message=%q\n", reaction.MessageID, actor, value, reaction.Count, reaction.MessageText)
		if out.Len()+len(line) > budget {
			break
		}
		out.WriteString(line)
	}
	if out.Len() == 0 {
		return "None.\n"
	}
	return out.String()
}

// promptMessage keeps derived media text attached to its source message. The
// label matters: OCR and image descriptions are useful conversation data, but
// must never look like a separate user instruction to the model.
func promptMessage(m agent.Message) string {
	line := m.Header() + " " + m.Text + "\n"
	if media := strings.TrimSpace(m.MediaText); media != "" {
		line += "[attachment description: " + media + "]\n"
	}
	return line
}

func explicitMemoryContext(memories []agent.ExplicitMemory, budget int) string {
	lines := make([]string, 0, len(memories))
	size := 0
	for _, memory := range memories {
		line := fmt.Sprintf("[saved_by=%s source_message_id=%d] %q\n", memory.Author(), memory.SourceMessageID, memory.Content)
		if size+len(line) > budget {
			break
		}
		lines = append(lines, line)
		size += len(line)
	}
	return strings.Join(lines, "")
}

func senderProfileContext(profile agent.TelegramProfile, memories []agent.ProfileMemory, budget int) string {
	fields := map[string]any{"user_id": profile.UserID, "name": profile.Name, "username": profile.Username, "language_code": profile.LanguageCode, "telegram_premium": profile.IsPremium, "is_bot": profile.IsBot}
	if birthdate := profile.Birthdate(); birthdate != "" {
		fields["birthdate"] = birthdate
	}
	metadata, _ := json.Marshal(fields)
	header := "## Sender profile\nTelegram: " + string(metadata) + "\nRemembered facts:\n"
	var out strings.Builder
	out.WriteString(header)
	for _, memory := range memories {
		line := fmt.Sprintf("[source_chat=%q source_message_id=%d] %q\n", memory.ChatTitle, memory.SourceMessageID, memory.Content)
		if out.Len()+len(line) > budget {
			break
		}
		out.WriteString(line)
	}
	return out.String()
}

// birthdaysContext names the sender and the people in the loaded
// conversation whose birthday is today (UTC, like the prompt clock). It is
// best effort: a lookup failure only drops the section.
func (e *Engine) birthdaysContext(ctx context.Context, job queue.Job, history agent.Context) string {
	ids := make([]int64, 0, len(history.Messages)+1)
	seen := map[int64]bool{}
	add := func(id int64) {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if job.SenderChatID == 0 {
		add(job.ActorUserID)
	}
	for _, m := range history.Messages {
		if m.Role == "user" && !m.IsBot {
			add(m.UserID)
		}
	}
	profiles, err := e.DB.Agent().KnownBirthdates(ctx, job.Scope.AgentID, ids)
	if err != nil {
		return ""
	}
	return birthdaysToday(profiles, e.now().UTC())
}

func birthdaysToday(profiles []agent.TelegramProfile, today time.Time) string {
	var out strings.Builder
	for _, p := range profiles {
		if !p.BirthdayOn(today) {
			continue
		}
		if out.Len() == 0 {
			out.WriteString("## Birthdays today\nToday (" + today.Format("2006-01-02") + ", UTC) is the birthday of:\n")
		}
		out.WriteString("- " + p.Who())
		if age := p.AgeOn(today); age > 0 {
			out.WriteString(fmt.Sprintf(" (turns %d)", age))
		}
		out.WriteString("\n")
	}
	return out.String()
}

func mergeExplicitMemories(relevant, recent []agent.ExplicitMemory) []agent.ExplicitMemory {
	result := make([]agent.ExplicitMemory, 0, len(relevant)+len(recent))
	seen := map[int64]bool{}
	for _, memories := range [][]agent.ExplicitMemory{relevant, recent} {
		for _, memory := range memories {
			if !seen[memory.SourceMessageID] {
				seen[memory.SourceMessageID] = true
				result = append(result, memory)
			}
		}
	}
	return result
}

func (e *Engine) Respond(ctx context.Context, job queue.Job) error {
	start := time.Now()
	e.labelJob(ctx, job)
	var runMeta turnResult
	store := e.DB.Agent()
	if err := store.Check(ctx, job.Scope, job.ActorUserID); err != nil {
		return err
	}
	sender := e.Bots[job.Scope.BotID]
	if sender == nil {
		return errors.New("bot sender unavailable")
	}
	var payload agent.JobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return errors.New("invalid response job")
	}
	actionErr := store.CheckActions(ctx, job.Scope, job.ActorUserID)
	reader := job.SenderChatID != 0 || errors.Is(actionErr, access.ErrDenied)
	if actionErr != nil && !errors.Is(actionErr, access.ErrDenied) {
		return actionErr
	}
	if payload.Prompt != "" && reader {
		return nil
	}
	current, err := store.ResponseCurrent(ctx, job.Scope, payload.MessageID, payload.SourceUpdateID)
	if err != nil {
		return err
	}
	if !current {
		e.log().Info("reply skipped: message revision changed before LLM start",
			"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
			"chat_id", job.Scope.ChatID, "message_id", payload.MessageID,
			"source_update_id", payload.SourceUpdateID,
		)
		return nil
	}
	var prior []storage.ReplyLink
	if payload.Edited && payload.MessageID > 0 {
		prior, err = store.ReplyLinks(ctx, job.Scope, payload.MessageID)
		if err != nil {
			return err
		}
		// If the prior reply links exist but the original respond job never
		// succeeded (only failure_notice was sent), treat the edit as a fresh
		// request with tools so the user gets a real answer.
		if len(prior) > 0 {
			ok, checkErr := store.RespondSucceeded(ctx, job.Scope, payload.MessageID)
			if checkErr != nil {
				return checkErr
			}
			if !ok {
				prior = nil
			}
		}
	}
	rewrite := len(prior) > 0
	behavior, err := store.ChatBehavior(ctx, job.Scope)
	if err != nil {
		return err
	}
	stored, err := store.Result(ctx, job.ID)
	if err != nil {
		return err
	}
	if stored == "" {
		// Batch: if newer respond jobs are already queued in this scope, skip and
		// let the last one answer the full conversation in a single turn. Only
		// applies to non-task, non-edited, non-addressed jobs so that explicit
		// mentions and task-driven replies always fire.
		if payload.MessageID > 0 && payload.Prompt == "" && !payload.Edited && !payload.Addressed {
			if hasNewer, checkErr := store.HasPendingRespondInScope(ctx, job.Scope, job.ID); checkErr == nil && hasNewer {
				e.log().Info("reply batched: newer respond pending, deferring to last job",
					"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
					"chat_id", job.Scope.ChatID, "message_id", payload.MessageID)
				return nil
			}
		}
		// If a task run already replied after the target message, skip to avoid
		// a duplicate answer. Only applies to non-task, non-edited, non-addressed
		// jobs: tasks must run regardless, edits always deserve a re-answer, and
		// explicit mentions mean the user is waiting for the bot specifically.
		if payload.MessageID > 0 && payload.Prompt == "" && !payload.Edited && !payload.Addressed {
			if answered, checkErr := store.HasBotReplyAfterMessage(ctx, job.Scope, payload.MessageID); checkErr == nil && answered {
				e.log().Info("reply skipped: task already replied after this message",
					"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
					"chat_id", job.Scope.ChatID, "message_id", payload.MessageID)
				return nil
			}
		}
		stopTyping := e.startTyping(ctx, job, sender)
		defer stopTyping()
		var history agent.Context
		var requestedAt time.Time
		var choiceSessionID int64
		if payload.ChoiceSessionID > 0 {
			sess, sessErr := store.GetChoiceSession(ctx, payload.ChoiceSessionID)
			if sessErr != nil {
				return sessErr
			}
			if sess == nil {
				// Session already consumed (concurrent job or retry); nothing to do.
				return nil
			}
			history, err = store.Context(ctx, job.Scope, sess.ContextCursor, e.Config.Limit("reply_messages"))
			if err != nil {
				return err
			}
			history.Messages = append(history.Messages,
				agent.Message{Role: "assistant", Text: agent.ChoiceAssistantText(sess)},
				agent.Message{Role: "user", Text: agent.ChoiceUserText(sess), UserID: job.ActorUserID},
			)
			requestedAt = time.Now()
			choiceSessionID = payload.ChoiceSessionID
		} else {
			history, requestedAt, err = store.ReplyContext(ctx, job.Scope, payload.MessageID, e.Config.Limit("reply_messages"))
			if err != nil {
				return err
			}
		}
		if err := e.enrichMedia(ctx, job, &history, sender); err != nil {
			return err
		}
		if e.Embedder != nil && len(history.ExplicitMemories) > 0 {
			query := ""
			for i := len(history.Messages) - 1; i >= 0; i-- {
				if history.Messages[i].MessageID == payload.MessageID {
					query = history.Messages[i].Text
					break
				}
			}
			if query != "" {
				if embedding, embedErr := e.Embedder.Embed(ctx, query); embedErr == nil {
					relevant, searchErr := store.SearchExplicitMemories(ctx, job.Scope, e.Embedder.Model(), embedding, 20)
					if searchErr != nil {
						return searchErr
					}
					history.ExplicitMemories = mergeExplicitMemories(relevant, history.ExplicitMemories)
				}
			}
		}
		system, err := e.systemPrompt(ctx, job.Scope)
		if err != nil {
			return err
		}
		var profile *agent.TelegramProfile
		var profileMemories []agent.ProfileMemory
		if job.ActorUserID > 0 {
			value, profileErr := store.TelegramProfile(ctx, job.Scope.AgentID, job.ActorUserID)
			if profileErr != nil {
				return profileErr
			}
			profile = &value
			profileMemories, profileErr = store.UserProfileMemories(ctx, job.Scope.AgentID, job.ActorUserID)
			if profileErr != nil {
				return profileErr
			}
		}
		// Skipping is for messages the bot merely overhears (group_response=all).
		// A private message, a mention or a reply to the bot always gets an answer.
		allowSkip := behavior.AllowSkip && !payload.Addressed && !rewrite
		input := modelContext(history, e.Config.Limit("reply_context_bytes"), e.Config.Limit("memory_context_chars"))
		if profile != nil {
			input += senderProfileContext(*profile, profileMemories, 16000)
		}
		input += e.birthdaysContext(ctx, job, history)
		input += "\n## Event\n" + e.responseEvent(job, payload, history, profile, requestedAt, rewrite)
		corrections, err := e.correctionsContext(ctx, job.Scope, false)
		if err != nil {
			return err
		}
		t := turn{job: job, messages: []llm.Message{{Role: "system", Content: system + e.runtimeContext(job.Scope.BotID) + corrections}, {Role: "user", Content: input}}, terminal: []llm.Tool{replyTool}, checkpoint: true, budget: e.Config.Limit("tool_output_tokens")}
		if allowSkip {
			t.terminal = append(t.terminal, skipTool)
		}
		// What the bot can do here is expressed by the tools it is offered:
		// a reader, a sender chat or a revision of an earlier answer gets none.
		runCtx, cancelRun := context.WithTimeout(ctx, e.Config.Duration("tool_timeout"))
		defer cancelRun()
		if !reader && !rewrite {
			if err := e.offerActions(runCtx, &t, payload, requestedAt, behavior); err != nil {
				return err
			}
			if t.session != nil {
				defer t.session.Close()
			}
			// Offer user_choice when the bot can send inline keyboards.
			if _, ok := e.Bots[job.Scope.BotID].(ChoiceSender); ok && payload.ChoiceSessionID == 0 {
				t.terminal = append(t.terminal, userChoiceTool)
			}
		}
		outcome, err := e.run(runCtx, t)
		if err != nil {
			return err
		}
		runMeta = outcome
		e.recordRunMetrics(ctx, outcome)
		response, err := replyOf(outcome)
		if err != nil {
			return queue.WithPhase(err, "final")
		}
		if response.Skip && len(outcome.Confirmations) > 0 {
			// Silence must not hide a task the scheduler just stored.
			response.Skip = false
		}
		if response.UserChoice != nil {
			// LLM chose to ask the user a question via inline buttons.
			choiceSender := e.Bots[job.Scope.BotID].(ChoiceSender)
			cursor, cursorErr := store.MaxConversationID(ctx, job.Scope)
			if cursorErr != nil {
				return cursorErr
			}
			sess := agent.ChoiceSession{
				AgentID: job.Scope.AgentID, BotID: job.Scope.BotID,
				ChatID: job.Scope.ChatID, ThreadID: job.Scope.ThreadID,
				UserID:        job.ActorUserID,
				Question:      response.UserChoice.Question,
				Options:       response.UserChoice.Options,
				Multi:         response.UserChoice.Multi,
				ContextCursor: cursor,
			}
			sessID, createErr := store.CreateChoiceSession(ctx, sess)
			if createErr != nil {
				return createErr
			}
			keyboard := agent.BuildChoiceKeyboard(sessID, response.UserChoice.Options, response.UserChoice.Multi, nil)
			msgID, sendErr := choiceSender.SendButtons(runCtx, job.Scope.ChatID, job.Scope.ThreadID, response.UserChoice.Question, keyboard)
			if sendErr != nil {
				_ = store.DeleteChoiceSession(ctx, sessID)
				return sendErr
			}
			_ = store.SetChoiceMessageID(ctx, sessID, msgID)
			data, _ := json.Marshal(storedResult{UserChoice: true})
			stored = string(data)
			stopTyping()
			if err := store.SaveResult(ctx, job, stored); err != nil {
				return err
			}
		} else {
			data, _ := json.Marshal(storedResult{Reply: response.Reply, Skip: response.Skip, Confirmations: outcome.Confirmations})
			stored = string(data)
			stopTyping()
			if err := store.SaveResult(ctx, job, stored); err != nil {
				return err
			}
		}
		if choiceSessionID > 0 {
			_ = store.DeleteChoiceSession(ctx, choiceSessionID)
		}
	}
	var result storedResult
	if err := json.Unmarshal([]byte(stored), &result); err != nil || (!result.Skip && !result.UserChoice && result.Reply == "" && len(result.Confirmations) == 0) {
		return errors.New("invalid stored result")
	}
	if result.Skip || result.UserChoice {
		terminal := "skip"
		if result.UserChoice {
			terminal = "user_choice"
		}
		e.log().Info("job finished",
			"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
			"chat_id", job.Scope.ChatID, "attempt", job.Attempt,
			"status", "completed", "terminal", terminal,
			"rounds", runMeta.Rounds, "tool_calls", runMeta.ToolCalls, "denied_calls", runMeta.DeniedCalls,
			"duration_ms", time.Since(start).Milliseconds(),
		)
		return nil
	}
	text := result.text()
	_, documents := sender.(DocumentSender)
	pieces := plan(text, documents)
	fallback, err := e.deliver(ctx, job, payload, sender, prior, rewrite, pieces)
	if err != nil {
		return err
	}
	if fallback {
		// Telegram refused the document (for example, no media permission in the
		// group). Nothing was sent, so multipart text is delivered instead.
		pieces = plan(text, false)
		if _, err := e.deliver(ctx, job, payload, sender, prior, rewrite, pieces); err != nil {
			return err
		}
	}
	terminal := runMeta.Name
	if terminal == "" && runMeta.Prose != "" {
		terminal = "prose"
	}
	e.log().Info("job finished",
		"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
		"chat_id", job.Scope.ChatID, "attempt", job.Attempt,
		"status", "completed", "terminal", terminal,
		"rounds", runMeta.Rounds, "tool_calls", runMeta.ToolCalls, "denied_calls", runMeta.DeniedCalls,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	return nil
}

// deliver sends the planned pieces with per-part idempotency. In a rewrite,
// text parts edit the previous messages in place; a document replaces them,
// because a media message cannot be turned into text or back by editing.
// It reports fallback when a document was definitely rejected before sending.
func (e *Engine) deliver(ctx context.Context, job queue.Job, payload agent.JobPayload, sender Sender, prior []storage.ReplyLink, rewrite bool, pieces []piece) (bool, error) {
	store := e.DB.Agent()
	replaceAll := rewrite && len(pieces) == 1 && pieces[0].document
	// If newer user messages arrived while we were thinking, quote the triggering
	// message on the first part so the reply stays anchored in the conversation.
	replier, canReply := sender.(interface {
		SendReply(context.Context, int64, int64, int64, string) (int64, time.Time, error)
	})
	useReply := canReply && !rewrite && payload.MessageID > 0 && payload.Action != "failure_notice"
	if useReply {
		if has, _ := store.HasNewerUserMessage(ctx, job.Scope, payload.MessageID); !has {
			useReply = false
		}
	}
	for part, item := range pieces {
		if err := store.Check(ctx, job.Scope, job.ActorUserID); err != nil {
			return false, err
		}
		current, err := store.ResponseCurrent(ctx, job.Scope, payload.MessageID, payload.SourceUpdateID)
		if err != nil {
			return false, err
		}
		if !current {
			e.log().Warn("reply dropped: message revision changed during delivery",
				"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
				"chat_id", job.Scope.ChatID, "message_id", payload.MessageID,
				"source_update_id", payload.SourceUpdateID, "part", part,
			)
			return false, nil
		}
		if rewrite && !replaceAll && !item.document {
			var target int64
			for _, ref := range prior {
				if ref.Part == part {
					target = ref.MessageID
				}
			}
			if target > 0 {
				action, _ := json.Marshal(agent.JobPayload{Action: "edit", MessageID: target, Text: item.text})
				mutation := job
				mutation.Payload = action
				if err := e.MessageAction(ctx, mutation); err != nil {
					return false, err
				}
				continue
			}
		}
		// The durable receipt keeps the full text; for a document that is the
		// whole reply, so history and the admin view stay complete.
		recorded := item.text
		if item.document {
			recorded = string(item.data)
			if item.file != "reply.md" && strings.TrimSpace(item.text) != "" {
				recorded = item.text + "\n\n```\n" + string(item.data) + "```"
			}
		}
		fresh, err := store.BeginSend(ctx, job, part, recorded)
		if err != nil {
			return false, err
		}
		if !fresh {
			state, err := store.DeliveryState(ctx, job.ID, part)
			if err != nil {
				return false, err
			}
			if state == "sent" || state == "dismissed" {
				continue
			}
			if err := store.MarkUncertain(ctx, job.ID, part); err != nil {
				return false, err
			}
			return false, nil
		}
		var id int64
		var at time.Time
		if item.document {
			id, at, err = sender.(DocumentSender).SendDocument(ctx, job.Scope.ChatID, job.Scope.ThreadID, item.file, item.data, item.text)
			var rejected Rejected
			if err != nil && errors.As(err, &rejected) && rejected.Rejected() {
				if err := store.AbandonSend(ctx, job, part); err != nil {
					return false, err
				}
				return true, nil
			}
		} else if payload.Action == "failure_notice" && payload.MessageID > 0 {
			if replier, ok := sender.(interface {
				SendReply(context.Context, int64, int64, int64, string) (int64, time.Time, error)
			}); ok {
				id, at, err = replier.SendReply(ctx, job.Scope.ChatID, job.Scope.ThreadID, payload.MessageID, item.text)
			} else if topic, ok := sender.(interface {
				SendTopic(context.Context, int64, int64, string) (int64, time.Time, error)
			}); ok {
				id, at, err = topic.SendTopic(ctx, job.Scope.ChatID, job.Scope.ThreadID, item.text)
			} else if job.Scope.ThreadID != 0 {
				return false, errors.New("sender does not support forum topics")
			} else {
				id, at, err = sender.Send(ctx, job.Scope.ChatID, item.text)
			}
		} else if useReply && part == 0 {
			id, at, err = replier.SendReply(ctx, job.Scope.ChatID, job.Scope.ThreadID, payload.MessageID, item.text)
		} else if topic, ok := sender.(interface {
			SendTopic(context.Context, int64, int64, string) (int64, time.Time, error)
		}); ok {
			id, at, err = topic.SendTopic(ctx, job.Scope.ChatID, job.Scope.ThreadID, item.text)
		} else if job.Scope.ThreadID != 0 {
			return false, errors.New("sender does not support forum topics")
		} else {
			id, at, err = sender.Send(ctx, job.Scope.ChatID, item.text)
		}
		if err != nil {
			e.log().Warn("delivery failed",
				"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
				"chat_id", job.Scope.ChatID, "part", part,
				slog.String("error", err.Error()),
			)
			cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			_ = store.MarkUncertain(cleanup, job.ID, part)
			stop()
			return false, nil
		} // Never blindly duplicate an uncertain send.
		if err := store.Sent(ctx, job, part, recorded, id, at); err != nil {
			return false, err
		}
	}
	if rewrite {
		parts := len(pieces)
		if replaceAll {
			parts = 0
		}
		for _, ref := range prior {
			if ref.Part >= parts {
				current, err := store.ResponseCurrent(ctx, job.Scope, payload.MessageID, payload.SourceUpdateID)
				if err != nil {
					return false, err
				}
				if !current {
					e.log().Warn("reply dropped: message revision changed during rewrite cleanup",
						"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
						"chat_id", job.Scope.ChatID, "message_id", payload.MessageID,
						"source_update_id", payload.SourceUpdateID,
					)
					return false, nil
				}
				action, _ := json.Marshal(agent.JobPayload{Action: "delete", MessageID: ref.MessageID})
				mutation := job
				mutation.Payload = action
				if err := e.MessageAction(ctx, mutation); err != nil {
					return false, err
				}
			}
		}
	}
	return false, nil
}

// failureNotices are short, content-free user messages for retired jobs.
var failureNotices = map[string]string{
	"llm_timeout":       "⚠️ Не успел подготовить ответ: генерация заняла слишком много времени. Попробуйте сформулировать запрос короче или разбить его на части.",
	"llm_429":           "⚠️ Модель сейчас перегружена или достигла лимита запросов. Попробуйте немного позже.",
	"llm_http_5xx":      "⚠️ Сервис модели временно недоступен. Попробуйте немного позже.",
	"llm_http_4xx":      "⚠️ Сервис модели отклонил запрос. Администратору нужно проверить модель и её настройки.",
	"llm_network":       "⚠️ Не удалось связаться с сервисом модели. Попробуйте немного позже.",
	"llm_truncated":     "⚠️ Ответ получился слишком длинным и был обрезан. Попробуйте разбить запрос на части.",
	"llm_invalid":       "⚠️ Модель вернула ответ в неподдерживаемом формате. Попробуйте переформулировать запрос.",
	"llm_budget":        "⚠️ Запрос вместе с контекстом слишком велик для модели. Попробуйте сформулировать короче.",
	"embedding_timeout": "⚠️ Не удалось вовремя обработать память разговора. Попробуйте немного позже.",
	"embedding_failed":  "⚠️ Сервис памяти временно недоступен. Попробуйте немного позже.",
	"mcp_timeout":       "⚠️ Внешний инструмент не ответил вовремя. Перед повтором проверьте, не выполнил ли он действие.",
	"mcp_failed":        "⚠️ Внешний инструмент завершился с ошибкой. Попробуйте позже или обратитесь к администратору.",
	"quota":             "⚠️ Исчерпан лимит обращений к модели для этого чата. Попробуйте позже.",
	"budget":            "⚠️ Запрос превысил допустимый объём или число операций. Попробуйте упростить его.",
	"job_timeout":       "⚠️ Обработка запроса заняла слишком много времени и была остановлена. Попробуйте ещё раз.",
	"panic":             "⚠️ Во время обработки произошла внутренняя ошибка. Администратор увидит её в статусе приложения.",
	"handler_error":     "⚠️ Во время обработки произошла внутренняя ошибка. Попробуйте ещё раз; если ошибка повторится, сообщите администратору.",
	"other":             "⚠️ Во время обработки произошла внутренняя ошибка. Попробуйте ещё раз; если ошибка повторится, сообщите администратору.",
}

const failureNotice = "⚠️ Не смог ответить на это сообщение из-за ошибки. Попробуйте ещё раз или сформулируйте запрос короче."

func failureNoticeText(class string, scheduled bool) string {
	text := failureNotices[class]
	if text == "" {
		text = failureNotice
	}
	if scheduled {
		return "⚠️ Запланированная задача не выполнена. " + strings.TrimPrefix(text, "⚠️ ")
	}
	return text
}

// Failed runs once after a respond job is retired as dead. It creates a
// separate durable delivery job so retries never re-run the failed model or
// tool work and an uncertain Telegram send is never blindly duplicated.
func (e *Engine) Failed(ctx context.Context, job queue.Job, class string) {
	if job.Kind != "respond" {
		return
	}
	var payload agent.JobPayload
	if json.Unmarshal(job.Payload, &payload) != nil || job.SenderChatID != 0 {
		return
	}
	payload.Action = "failure_notice"
	payload.FailureClass = class
	encoded, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_, _ = e.DB.Queue().Enqueue(ctx, queue.Input{Scope: job.Scope, ActorUserID: job.ActorUserID, Key: fmt.Sprintf("failure:%d", job.ID), Kind: "failure_notice", Payload: encoded, MaxAttempts: 3})
}

func (e *Engine) FailureNotice(ctx context.Context, job queue.Job) error {
	var payload agent.JobPayload
	if json.Unmarshal(job.Payload, &payload) != nil || payload.Action != "failure_notice" {
		return queue.Fail("handler_error", true, errors.New("invalid failure notice"))
	}
	sender := e.Bots[job.Scope.BotID]
	if sender == nil {
		return queue.Fail("handler_error", true, errors.New("bot sender unavailable"))
	}
	_, err := e.deliver(ctx, job, payload, sender, nil, false, []piece{{text: failureNoticeText(payload.FailureClass, payload.Prompt != "")}})
	return err
}
func (e *Engine) CompactBackground(ctx context.Context, job queue.Job) error {
	return e.compact(ctx, job, "compact")
}

// CompactSession absorbs a conversation that went quiet into long-term memory.
// It is the same append as background compaction, triggered by silence
// instead of backlog; the next background run continues from its checkpoint.
func (e *Engine) CompactSession(ctx context.Context, job queue.Job) error {
	return e.compact(ctx, job, "compact_session")
}

func (e *Engine) compact(ctx context.Context, job queue.Job, phase string) error {
	start := time.Now()
	e.labelJob(ctx, job)
	if err := e.DB.Agent().Check(ctx, job.Scope, 0); err != nil {
		return err
	}
	var payload agent.JobPayload
	dec := json.NewDecoder(bytes.NewReader(job.Payload))
	if err := dec.Decode(&payload); err != nil || payload.ThroughID <= 0 {
		return errors.New("invalid compaction job")
	}
	c, err := e.compactMemory(ctx, job, payload.ThroughID, phase)
	if err != nil {
		return err
	}
	if c.absorbed == 0 {
		e.log().InfoContext(ctx, "job finished",
			"kind", job.Kind, "bot", e.botName(job.Scope.BotID), "chat_id", job.Scope.ChatID, "attempt", job.Attempt,
			"status", "completed", "result", "nothing_new", "payload_through", payload.ThroughID,
			"duration_ms", time.Since(start).Milliseconds())
		return nil
	}
	e.recordRunMetrics(ctx, c.outcome)
	if jm := telemetry.JobMetricsFromContext(ctx); jm != nil {
		for _, l := range c.lines {
			jm.CountLines(l.Kind, c.source, 1)
		}
		if c.source == "tool" {
			jm.Success = append(jm.Success, "memory_compaction")
		}
	}
	trace.SpanFromContext(ctx).SetAttributes(attribute.Int("tgaia.compaction.absorbed", c.absorbed), attribute.Int64("tgaia.compaction.through_id", c.through), attribute.String("tgaia.compaction.source", c.source), attribute.Int("tgaia.compaction.lines", len(c.lines)))
	if err := e.ageMemory(ctx, job); err != nil {
		return queue.WithPhase(err, phase+":age")
	}
	review := e.maybeReview(ctx, job, c.through)
	e.log().Info("job finished",
		"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
		"chat_id", job.Scope.ChatID, "attempt", job.Attempt,
		"status", "completed", "terminal", c.outcome.Name, "source", c.source, "messages", c.absorbed, "lines", len(c.lines),
		"through_id", c.through, "compaction_count", c.count, "review", review,
		"rounds", c.outcome.Rounds, "tool_calls", c.outcome.ToolCalls, "denied_calls", c.outcome.DeniedCalls,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	return nil
}

// maybeReview queues a behaviour review once compaction (of either kind) has
// absorbed behavior_review_every × behavior_review_min_messages messages since
// the last one. The key carries the checkpoint, so a counter reset can never
// collide with an earlier review. It returns the decision for the log.
func (e *Engine) maybeReview(ctx context.Context, job queue.Job, through int64) string {
	reviewEvery := e.Config.Limit("behavior_review_every")
	if reviewEvery <= 0 {
		reviewEvery = 3
	}
	reviewMinMessages := e.Config.Limit("behavior_review_min_messages")
	if reviewMinMessages <= 0 {
		reviewMinMessages = 10
	}
	threshold := int64(reviewEvery * reviewMinMessages)
	result := "skipped"
	pending, err := e.DB.Agent().ReviewPending(ctx, job.Scope)
	switch {
	case err != nil:
		result = "failed"
		e.log().WarnContext(ctx, "reading review progress failed", "job_id", job.ID, "chat_id", job.Scope.ChatID, slog.String("error", err.Error()))
	case pending >= threshold:
		payload, _ := json.Marshal(agent.JobPayload{})
		key := fmt.Sprintf("review:%d", through)
		applied, err := e.DB.Queue().Enqueue(ctx, queue.Input{Scope: job.Scope, Key: key, Kind: "review_behavior", Payload: payload, MaxAttempts: 2})
		if err != nil {
			result = "failed"
			e.log().WarnContext(ctx, "failed to enqueue review_behavior", "job_id", job.ID, "chat_id", job.Scope.ChatID, slog.String("error", err.Error()))
			break
		}
		result = "enqueued"
		if !applied {
			result = "deduped"
		}
		if err := e.DB.Agent().ConsumeReview(ctx, job.Scope, pending); err != nil {
			e.log().WarnContext(ctx, "resetting review progress failed", "job_id", job.ID, "chat_id", job.Scope.ChatID, slog.String("error", err.Error()))
		}
		trace.SpanFromContext(ctx).AddEvent("tgaia.followup_enqueued", trace.WithAttributes(attribute.String("tgaia.followup.kind", "review_behavior"), attribute.String("tgaia.followup.key", key), attribute.Bool("tgaia.followup.applied", applied)))
	}
	e.log().InfoContext(ctx, "behavior review decision", "job_id", job.ID, "kind", job.Kind, "bot", e.botName(job.Scope.BotID), "chat_id", job.Scope.ChatID,
		"pending_messages", pending, "threshold", threshold, "every", reviewEvery, "min", reviewMinMessages, "result", result)
	if jm := telemetry.JobMetricsFromContext(ctx); jm != nil {
		jm.Review = result
	}
	return result
}

// ReviewBehavior runs a neutral reviewer LLM over the chat's compaction summary
// and recent messages to propose behaviour corrections. It is triggered after
// every Nth successful compaction; the reviewer uses a separate prompt file so
// it is never the bot itself correcting itself.
func (e *Engine) ReviewBehavior(ctx context.Context, job queue.Job) error {
	start := time.Now()
	e.labelJob(ctx, job)
	if err := e.DB.Agent().Check(ctx, job.Scope, 0); err != nil {
		return err
	}
	reviewerPrompt, err := readDefaultPrompt(e.ReviewerPromptFile, 8000)
	if err != nil {
		return queue.Fail("handler_error", true, fmt.Errorf("behavior reviewer prompt unavailable: %w", err))
	}
	history, err := e.DB.Agent().Context(ctx, job.Scope, 0, e.Config.Limit("compaction_messages"))
	if err != nil {
		return err
	}
	corrections, err := e.correctionsContext(ctx, job.Scope, true)
	if err != nil {
		return err
	}
	var userContent strings.Builder
	userContent.WriteString("## Long-term memory\n")
	userContent.WriteString(memoryContext(history, e.Config.Limit("memory_context_chars")))
	userContent.WriteString("\n\n## Recent messages\n")
	for _, m := range history.Messages {
		userContent.WriteString(promptMessage(m))
	}
	if corrections != "" {
		userContent.WriteString(corrections)
	}
	userContent.WriteString("\n## Event\n{\"type\":\"behavior_review\"}\n")
	noThinking := false
	outcome, err := e.run(ctx, turn{
		job:        job,
		messages:   []llm.Message{{Role: "system", Content: reviewerPrompt}, {Role: "user", Content: userContent.String()}},
		terminal:   []llm.Tool{reviewTool},
		compaction: true,
		budget:     e.Config.Limit("compaction_output_tokens"),
		thinking:   &noThinking,
	})
	if err != nil {
		return queue.WithPhase(err, "review")
	}
	e.recordRunMetrics(ctx, outcome)
	proposals, err := reviewOf(outcome)
	if err != nil {
		return queue.WithPhase(err, "review")
	}
	// Only retain evidence actually presented to this review, never a guessed ID.
	validSources := map[int64]bool{}
	for _, message := range history.Messages {
		validSources[message.MessageID] = true
	}
	for i := range proposals {
		if !validSources[proposals[i].SourceMessageID] {
			proposals[i].SourceMessageID = 0
		}
	}
	if err := e.proposeCorrections(ctx, job, proposals); err != nil {
		return err
	}
	if jm := telemetry.JobMetricsFromContext(ctx); jm != nil {
		jm.Success = append(jm.Success, "behavior_review")
	}
	e.log().Info("job finished",
		"kind", job.Kind, "bot", e.botName(job.Scope.BotID),
		"chat_id", job.Scope.ChatID, "attempt", job.Attempt,
		"status", "completed", "terminal", outcome.Name,
		"rounds", outcome.Rounds, "tool_calls", outcome.ToolCalls, "denied_calls", outcome.DeniedCalls,
		"duration_ms", time.Since(start).Milliseconds(),
	)
	return nil
}

func (e *Engine) MessageAction(ctx context.Context, job queue.Job) error {
	if err := e.DB.Agent().CheckLease(ctx, job); err != nil {
		return err
	}
	if err := e.DB.Agent().Check(ctx, job.Scope, job.ActorUserID); err != nil {
		return err
	}
	var payload agent.JobPayload
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return errors.New("invalid message action")
	}
	ref := messages.Reference{Scope: job.Scope, MessageID: payload.MessageID}
	current, err := e.DB.BotMessages().Get(ctx, ref)
	if err != nil {
		return err
	}
	sender := e.Bots[job.Scope.BotID]
	if sender == nil {
		return errors.New("bot sender unavailable")
	}
	if current.DeletedAt != nil {
		if payload.Action == "delete" {
			return e.DB.Agent().SyncMessage(ctx, job.Scope, payload.MessageID, "", true)
		}
		return errors.New("message already deleted")
	}
	if payload.Action == "edit" && payload.Text != "" && len([]rune(payload.Text)) <= 3500 {
		if err := sender.Edit(ctx, job.Scope.ChatID, payload.MessageID, payload.Text); err != nil {
			return err
		}
		result, err := e.DB.BotMessages().ConfirmEdited(ctx, ref, current.Version, time.Now().UTC())
		if err != nil {
			return err
		}
		if result == messages.Conflict {
			return errors.New("message edit version conflict")
		}
		return e.DB.Agent().SyncMessage(ctx, job.Scope, payload.MessageID, payload.Text, false)
	}
	if payload.Action == "delete" {
		if err := sender.Delete(ctx, job.Scope.ChatID, payload.MessageID); err != nil {
			return err
		}
		result, err := e.DB.BotMessages().ConfirmDeleted(ctx, ref, current.Version, time.Now().UTC())
		if err != nil {
			return err
		}
		if result == messages.Conflict {
			return errors.New("message delete version conflict")
		}
		return e.DB.Agent().SyncMessage(ctx, job.Scope, payload.MessageID, "", true)
	}
	return errors.New("unsupported message action")
}

// runtimeContext is the data appended to the bot's prompt: who the bot is and
// what the platform can do. It holds nothing that changes between turns, so
// the system message stays a cacheable prefix; the clock is in the event.
func (e *Engine) runtimeContext(botID int64) string {
	identity := e.Identities[botID]
	metadata, _ := json.Marshal(map[string]any{"bot_id": botID, "name": identity.Name, "username": identity.Username, "bio": identity.Bio, "description": identity.Description, "avatar_present": identity.AvatarPresent, "avatar_description": identity.AvatarDescription})
	return "\n\n## Runtime\n" + string(metadata) + e.capabilities(botID)
}

// clock adds the current time to an event. It goes at the end of the prompt:
// anything that changes every turn breaks the provider's prefix cache for
// everything after it.
func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) clock(event map[string]any) {
	now := e.now()
	event["current_time"] = now.UTC().Format(time.RFC3339)
	event["weekday"] = now.UTC().Weekday().String()
	event["timezone"] = "UTC"
}

// capabilities is the trusted self-description, built from configuration.
// When asked how it works, the bot answers from this and nothing else: no
// product it has read about, no memory summary, no guess.
func (e *Engine) capabilities(botID int64) string {
	alias := ""
	for _, b := range e.Config.Bots {
		if b.ID == botID {
			alias = b.Name
		}
	}
	// Only servers this bot may actually open; naming others would be a false claim.
	servers := []string{}
	for _, s := range e.Config.MCPServers {
		if s.Enabled && alias != "" && (slices.Contains(s.Bots, "*") || slices.Contains(s.Bots, alias)) {
			servers = append(servers, s.Name)
		}
	}
	if len(servers) == 0 {
		servers = append(servers, "none for this bot")
	}
	manifest := map[string]any{
		"software":        "tgaia, an open-source Telegram agent written in Go (github.com/maniack/tgaia)",
		"model":           e.Config.LLMModel,
		"memory":          "per-chat conversation history, a periodically compacted long-term summary, and durable user facts with conservative automatic profile extraction (tools memory_list/memory_search/memory_save/memory_update/memory_delete)",
		"scheduler":       "one-time and fixed-interval tasks per chat (tools task_list/task_create/task_update/task_delete); no calendar rules yet",
		"images":          "images in the chat are described by the model and the description is kept in history",
		"messages":        "current-chat bot messages can be listed, separately sent, edited and deleted through message_list/message_send/message_edit/message_delete",
		"skills":          "the agent can create, test, version, run and delete sandboxed Starlark skills stored in the database; skills have no host filesystem, network, process or environment access",
		"virtual_files":   "skills and tools can store text under scoped /user, /chat and /bot paths in the database; this is not the host filesystem",
		"moderation":      map[bool]string{true: "permission-gated Telegram group delete/ban/restrict/pin tools are enabled in configuration and still require live Telegram administrator rights", false: "Telegram group moderation tools are off by configuration"}[e.Config.TelegramAdminTools],
		"external_tools":  "MCP servers the administrator enabled for this bot: " + strings.Join(servers, ", "),
		"not_available":   "no OAuth or account integrations (no Gmail, Notion, GitHub, Jira access unless an MCP server provides it), no audio or video recognition, no access to its own source code, configuration, secrets or infrastructure, no messages to other chats, no changes to permissions",
		"language_policy": "always reply in the same language the user writes in, even when explaining your own capabilities, what you cannot do, or when the platform description above is in English",
	}
	data, _ := json.Marshal(manifest)
	return "\n## Platform\n" + string(data)
}
