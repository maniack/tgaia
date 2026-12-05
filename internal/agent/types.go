package agent

import (
	"fmt"
	"strings"
	"time"

	"github.com/maniack/tgaia/internal/chat"
)

type Attachment struct {
	Kind   string `json:"kind"`
	FileID string `json:"file_id"`
	MIME   string `json:"mime_type"`
	Name   string `json:"file_name"`
	Size   int64  `json:"file_size"`
}
type Incoming struct {
	ReplyMessageID int64
	SenderChatID   int64
	Edited         bool
	Attachments    []Attachment
	Scope          chat.Scope
	UpdateID       int64
	MessageID      int64
	UserID         int64
	Username       string
	Name           string
	LanguageCode   string
	IsPremium      bool
	IsBot          bool
	ChatType       string
	Title          string
	IsForum        bool
	Text           string
	SentAt         time.Time
	Respond        bool
}
type Message struct {
	ThreadID     int64  `json:"thread_id"`
	SenderChatID int64  `json:"sender_chat_id"`
	UpdateID     int64  `json:"update_id"`
	Attachments  string `json:"attachments"`
	MediaText    string `json:"media_text"`
	ID           int64  `json:"id"`
	MessageID    int64  `json:"message_id"`
	UserID       int64  `json:"user_id"`
	Role         string `json:"role"`
	Text         string `json:"text"`
	SentAt       int64  `json:"sent_at"`
	// Sender identity as last seen (seen_users), so the model can tell people apart.
	Username string `json:"username,omitempty"`
	Name     string `json:"name,omitempty"`
	IsBot    bool   `json:"is_bot,omitempty"`
	// ReplyToMessageID is the message this one replied to (0 when none).
	ReplyToMessageID int64 `json:"reply_to_message_id"`
	// Quoted is the replied-to message when it lies outside the loaded window;
	// filled by the store, never persisted.
	Quoted string `json:"-" gorm:"-"`
}

// Header formats the prompt header of a history line: role, IDs, sender and
// the reply target, with the quoted text when it is not otherwise visible.
func (m Message) Header() string {
	h := fmt.Sprintf("[%s message_id=%d from=%s sender_chat=%d", m.Role, m.MessageID, m.Who(), m.SenderChatID)
	if m.IsBot {
		h += " is_bot=true"
	}
	if m.ReplyToMessageID > 0 {
		h += fmt.Sprintf(" reply_to=%d", m.ReplyToMessageID)
	}
	h += "]"
	if m.Quoted != "" {
		h += " (quoted message " + m.Quoted + ")"
	}
	return h
}

// Who formats a sender for prompts: name, @username and the stable user ID.
func (m Message) Who() string { return who(m.UserID, m.Name, m.Username) }

func who(id int64, name, username string) string {
	parts := make([]string, 0, 3)
	if name != "" {
		parts = append(parts, fmt.Sprintf("%q", name))
	}
	if username != "" {
		parts = append(parts, "@"+username)
	}
	parts = append(parts, fmt.Sprintf("id=%d", id))
	return strings.Join(parts, " ")
}

type Task struct {
	ThreadID   int64  `json:"thread_id"`
	ID         string `json:"id"`
	AgentID    string `json:"agent_id"`
	BotID      int64  `json:"bot_id"`
	ChatID     int64  `json:"chat_id"`
	UserID     int64  `json:"user_id"`
	Prompt     string `json:"prompt"`
	RunAt      int64  `json:"run_at"`
	IntervalMS int64  `json:"interval_ms"`
	Active     bool   `json:"active"`
	Version    int64  `json:"version"`
	// MaxRuns limits how many times a recurring task fires (0 = unlimited).
	// RunCount is incremented each time a task run is enqueued.
	// UntilAt is a Unix millisecond timestamp after which the task stops firing (0 = no expiry).
	MaxRuns  int64 `json:"max_runs,omitempty"`
	RunCount int64 `json:"run_count,omitempty"`
	UntilAt  int64 `json:"until_at,omitempty"`
}
type Conversation struct {
	ThreadID int64  `json:"thread_id"`
	AgentID  string `json:"agent_id"`
	BotID    int64  `json:"bot_id"`
	ChatID   int64  `json:"chat_id"`
	Title    string `json:"title"`
	Kind     string `json:"kind"`
	IsForum  bool   `json:"is_forum"`
	Blocked  bool   `json:"blocked"`
}
type Summary struct {
	Content      string `json:"content"`
	ThroughID    int64  `json:"through_id"`
	ThroughAt    int64  `json:"through_at" gorm:"-"`
	PendingCount int64  `json:"pending_count" gorm:"-"`
}
type ExplicitMemory struct {
	SourceMessageID int64  `json:"source_message_id"`
	SourceUpdateID  int64  `json:"source_update_id"`
	CreatedBy       int64  `json:"created_by"`
	Content         string `json:"content"`
	EmbeddingModel  string `json:"-"`
	Embedding       string `json:"-"`
	CreatedAt       int64  `json:"created_at"`
	// Author identity as last seen, for unambiguous attribution in prompts.
	CreatedByUsername string `json:"created_by_username,omitempty"`
	CreatedByName     string `json:"created_by_name,omitempty"`
}

// ProfileMemory is an explicit memory attributed to one person, with enough
// conversation identity for administrators to inspect or remove its source.
type ProfileMemory struct {
	AgentID         string `json:"agent_id"`
	BotID           int64  `json:"bot_id"`
	ChatID          int64  `json:"chat_id"`
	ThreadID        int64  `json:"thread_id"`
	ChatTitle       string `json:"chat_title"`
	SourceMessageID int64  `json:"source_message_id"`
	Content         string `json:"content"`
	CreatedAt       int64  `json:"created_at"`
}

type TelegramProfile struct {
	AgentID      string `json:"agent_id"`
	UserID       int64  `json:"user_id"`
	Username     string `json:"username"`
	Name         string `json:"name"`
	LanguageCode string `json:"language_code"`
	IsPremium    bool   `json:"is_premium"`
	IsBot        bool   `json:"is_bot"`
	// Birthdate parts from getChat; zero means unknown. BirthYear is also zero
	// when the user shares only the day and month.
	BirthDay   int `json:"birth_day"`
	BirthMonth int `json:"birth_month"`
	BirthYear  int `json:"birth_year"`
}

// Birthdate formats the known birthdate as YYYY-MM-DD, or MM-DD without a
// year; it is empty when unknown.
func (p TelegramProfile) Birthdate() string {
	if p.BirthDay <= 0 || p.BirthMonth <= 0 {
		return ""
	}
	if p.BirthYear > 0 {
		return fmt.Sprintf("%04d-%02d-%02d", p.BirthYear, p.BirthMonth, p.BirthDay)
	}
	return fmt.Sprintf("%02d-%02d", p.BirthMonth, p.BirthDay)
}

// BirthdayOn reports whether the profile's birthday falls on the given day.
// In non-leap years a 29 February birthday is celebrated on 28 February.
func (p TelegramProfile) BirthdayOn(day time.Time) bool {
	if p.BirthDay <= 0 || p.BirthMonth <= 0 {
		return false
	}
	month, date := day.Month(), day.Day()
	if p.BirthMonth == 2 && p.BirthDay == 29 && month == time.February && date == 28 && !isLeap(day.Year()) {
		return true
	}
	return int(month) == p.BirthMonth && date == p.BirthDay
}

// AgeOn is the age reached on the given day, or zero when the year is hidden.
func (p TelegramProfile) AgeOn(day time.Time) int {
	if p.BirthYear <= 0 || p.BirthYear > day.Year() {
		return 0
	}
	age := day.Year() - p.BirthYear
	if int(day.Month()) < p.BirthMonth || (int(day.Month()) == p.BirthMonth && day.Day() < p.BirthDay && !p.BirthdayOn(day)) {
		age--
	}
	return age
}

func (p TelegramProfile) Who() string { return who(p.UserID, p.Name, p.Username) }

func isLeap(year int) bool { return year%4 == 0 && (year%100 != 0 || year%400 == 0) }

type ChatBehavior struct {
	AgentID        string `json:"agent_id"`
	BotID          int64  `json:"bot_id"`
	ChatID         int64  `json:"chat_id"`
	GroupResponse  string `json:"group_response"`
	RespondToBots  bool   `json:"respond_to_bots"`
	LoopProtection bool   `json:"loop_protection"`
	// ChatToolRounds and ChatToolCalls override the global tool_rounds and
	// tool_calls limits for this chat. Zero means "use the global default".
	ChatToolRounds int `json:"chat_tool_rounds"`
	ChatToolCalls  int `json:"chat_tool_calls"`
	// AllowSkip lets the model reply with skip:true to suppress sending a
	// message when there is nothing meaningful to say.
	AllowSkip bool `json:"allow_skip"`
	// AutoApproveCorrections applies the bot's own behaviour corrections in
	// this chat without an operator's review.
	AutoApproveCorrections bool  `json:"auto_approve_corrections"`
	Version                int64 `json:"version"`
	// Kind is the Telegram chat type: "private", "group", "supergroup", "channel".
	Kind string `json:"kind,omitempty"`
}

// ReactionUpdate is the current reaction set reported by Telegram for one
// actor and one bot-authored message. An empty Reactions slice removes that
// actor's previous reactions. It is passive feedback and never creates a job.
type ReactionUpdate struct {
	AgentID       string
	BotID         int64
	ChatID        int64
	MessageID     int64
	UpdateID      int64
	ActorType     string
	ActorID       int64
	ActorName     string
	ActorUsername string
	ActorIsBot    bool
	Reactions     []Reaction
	UpdatedAt     time.Time
}

type Reaction struct {
	Type  string
	Value string
	Count int
}

// MessageReaction is passive feedback supplied to the model on a later
// message. MessageText is a bounded preview of the bot message it targeted.
type MessageReaction struct {
	MessageID     int64
	ActorType     string
	ActorID       int64
	ActorName     string
	ActorUsername string
	ActorIsBot    bool
	Type          string
	Value         string
	Count         int
	UpdatedAt     int64
	MessageText   string
}

func (m ExplicitMemory) Author() string {
	return who(m.CreatedBy, m.CreatedByName, m.CreatedByUsername)
}

// Episode is one entry in the tiered memory hierarchy. Session episodes are
// detailed per-conversation summaries; background is the compressed long-term
// record. Both live in the memory_episodes table.
type Episode struct {
	Kind        string `json:"kind"`
	PeriodStart int64  `json:"period_start"`
	ThroughID   int64  `json:"through_id"`
	Content     string `json:"content"`
}

// MemoryEvent is one line of a chat's long-term memory: a dated event, a
// directive the bot must follow, or a stable note. Events age from single
// events into day and week rollups; directives and notes do not age.
type MemoryEvent struct {
	ID          int64  `json:"id"`
	Kind        string `json:"kind"`        // event, directive or note
	Date        string `json:"date"`        // YYYY-MM-DD; for a week rollup, its first day
	Granularity string `json:"granularity"` // event, day or week
	Content     string `json:"content"`
	ThroughID   int64  `json:"through_id"`
	CreatedAt   int64  `json:"created_at"`
}

// Memory kinds and granularities.
const (
	MemoryEventKind = "event"
	MemoryDirective = "directive"
	MemoryNote      = "note"
	GrainEvent      = "event"
	GrainDay        = "day"
	GrainWeek       = "week"
)

type Context struct {
	Summary Summary
	// Memory holds the chat's long-term memory lines: directives and notes
	// first, then events in chronological order.
	Memory           []MemoryEvent
	Episodes         []Episode // legacy session episodes between background and raw messages, oldest first
	Knowledge        string
	ExplicitMemories []ExplicitMemory
	Reactions        []MessageReaction
	Messages         []Message
}
type JobPayload struct {
	Edited bool `json:"edited,omitempty"`
	// Addressed marks a message aimed at the bot (private chat, mention, reply
	// to the bot) rather than one picked up by group_response=all. Only
	// unaddressed messages may be answered with skip.
	Addressed      bool   `json:"addressed,omitempty"`
	SourceUpdateID int64  `json:"source_update_id,omitempty"`
	FailureClass   string `json:"failure_class,omitempty"`
	Action         string `json:"action,omitempty"`
	Text           string `json:"text,omitempty"`
	Prompt         string `json:"prompt"`
	// Scheduled-run metadata, shown to the model as event data.
	TaskID     string `json:"task_id,omitempty"`
	DueAt      int64  `json:"due_at,omitempty"`
	IntervalMS int64  `json:"interval_ms,omitempty"`
	ThroughID  int64  `json:"through_id"`
	MessageID  int64  `json:"message_id"`
	// ChoiceSessionID is set on respond jobs created by user_choice callbacks.
	// When non-zero, Respond injects the choice context instead of loading
	// normal reply history.
	ChoiceSessionID int64 `json:"choice_session_id,omitempty"`
}

// InlineButton is one cell in a Telegram inline keyboard.
type InlineButton struct {
	Text         string `json:"text"`
	CallbackData string `json:"callback_data"`
}

// ChoiceSession is a pending user_choice question waiting for a button tap.
type ChoiceSession struct {
	ID            int64
	AgentID       string
	BotID         int64
	ChatID        int64
	ThreadID      int64
	UserID        int64
	MessageID     int64
	Question      string
	Options       []string
	Multi         bool
	Selected      []int
	State         string // "open" | "done" | "expired"
	ContextCursor int64
	ExpiresAt     int64 // unix seconds
}

// Callback carries the parsed fields of a Telegram callback_query update.
type Callback struct {
	QueryID   string
	Data      string
	UserID    int64
	Username  string
	ChatID    int64
	MessageID int64
}

// CallbackResult is what AcceptCallback returns to the app layer.
type CallbackResult struct {
	// Action is one of "ignore", "toast", "toggle", "done", "expired".
	Action string
	Toast  string
	// Session is the updated session (populated for toggle/done/expired).
	Session *ChoiceSession
}

// ReviewOperation is one instruction from the behaviour reviewer.
// Action is one of "add", "replace", "merge", "remove".
type ReviewOperation struct {
	SourceMessageID int64   `json:"source_message_id,omitempty"`
	Action          string  `json:"action"`
	ID              int64   `json:"id,omitempty"`
	IDs             []int64 `json:"ids,omitempty"`
	Text            string  `json:"text,omitempty"`
	Reason          string  `json:"reason"`
}

// Correction is a behaviour change for one bot in one chat, proposed by the
// bot itself during memory compaction. Only approved corrections reach the
// bot's context; an operator approves them or enables auto-approval.
type Correction struct {
	SourceMessageID int64  `json:"source_message_id"`
	SourceThreadID  int64  `json:"source_thread_id"`
	ID              int64  `json:"id"`
	AgentID         string `json:"agent_id"`
	BotID           int64  `json:"bot_id"`
	ChatID          int64  `json:"chat_id"`
	Text            string `json:"text"`
	Reason          string `json:"reason"`
	Status          string `json:"status"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
	Version         int64  `json:"version"`
}
