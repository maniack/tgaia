package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/config"
)

// A reply to a message shows reply_to in the prompt, and when the quoted
// message has left the history window its text is still supplied.
func TestReplyTargetIsVisibleToTheModel(t *testing.T) {
	e, model, _, scope := engineFixture(t)
	ctx := context.Background()
	e.Config.Limits = map[string]string{"reply_messages": "2"}
	accept(t, e, scope, 1, "Вот план: пицца в четверг", false)
	accept(t, e, scope, 2, "noise one", false)
	accept(t, e, scope, 3, "noise two", false)
	if err := e.DB.Agent().Accept(ctx, agent.Incoming{Scope: scope, UpdateID: 4, MessageID: 4, UserID: 7, ChatType: "private", Title: "test", Text: "а это во сколько?", ReplyMessageID: 1, SentAt: time.Now(), Respond: true}); err != nil {
		t.Fatal(err)
	}
	job := take(t, e, "respond")
	if err := e.Respond(ctx, *job); err != nil {
		t.Fatal(err)
	}
	in := model.input[1].Content
	if !strings.Contains(in, "message_id=4 from=id=7 sender_chat=0 reply_to=1] (quoted message [user from=id=7] Вот план: пицца в четверг) а это во сколько?") {
		t.Fatalf("reply target or quote missing:\n%s", in)
	}
	// Inside the window, only the reference is shown; the text is already there.
	e.Config.Limits = map[string]string{"reply_messages": "30"}
	if err := e.DB.Agent().Accept(ctx, agent.Incoming{Scope: scope, UpdateID: 5, MessageID: 5, UserID: 7, ChatType: "private", Title: "test", Text: "и где?", ReplyMessageID: 1, SentAt: time.Now(), Respond: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Queue().Complete(ctx, job.Receipt); err != nil {
		t.Fatal(err)
	}
	job = take(t, e, "respond")
	if err := e.Respond(ctx, *job); err != nil {
		t.Fatal(err)
	}
	in = model.input[1].Content
	if !strings.Contains(in, "message_id=5 from=id=7 sender_chat=0 reply_to=1] и где?") || strings.Count(in, "quoted message") != 0 {
		t.Fatalf("in-window reply should carry only the reference:\n%s", in)
	}
}

// The system prompt carries a code-built self-description so the model does
// not describe itself from whatever it has read.
func TestSelfDescriptionComesFromConfiguration(t *testing.T) {
	e, model, _, scope := engineFixture(t)
	e.Config = config.App{LLMModel: "gemma-4-26B", Bots: []config.Bot{{ID: 1, Name: "walrus"}}, MCPServers: []config.MCPServer{{Name: "webtools", Enabled: true, Bots: []string{"walrus"}}, {Name: "disabled", Enabled: false, Bots: []string{"*"}}, {Name: "otherbot", Enabled: true, Bots: []string{"other"}}}}
	e.Identities = map[int64]BotIdentity{1: {Name: "Cyber Walrus", Username: "walrus_bot", Bio: "A concise walrus bio", Description: "A sociable arctic assistant", AvatarPresent: true, AvatarDescription: "A friendly neon-blue cybernetic walrus."}}
	accept(t, e, scope, 1, "как ты устроен?", true)
	job := take(t, e, "respond")
	if err := e.Respond(context.Background(), *job); err != nil {
		t.Fatal(err)
	}
	system := model.input[0].Content
	for _, want := range []string{"## Platform", `"model":"gemma-4-26B"`, "webtools", "no OAuth", "task_create", `"bio":"A concise walrus bio"`, `"description":"A sociable arctic assistant"`, `"avatar_description":"A friendly neon-blue cybernetic walrus."`} {
		if !strings.Contains(system, want) {
			t.Fatalf("system prompt lacks %q", want)
		}
	}
	if strings.Contains(system, "disabled") || strings.Contains(system, "otherbot") {
		t.Fatal("disabled or other bot's MCP server advertised")
	}
	// The clock changes every turn: it lives in the event at the end of the
	// prompt, so the system message stays a cacheable prefix.
	if strings.Contains(system, "current_time") || !strings.Contains(model.input[1].Content, `"current_time":`) || !strings.Contains(model.input[1].Content, `"weekday":`) {
		t.Fatal("clock not moved from the system message to the event")
	}
}

func TestImageDescriptionFeedsReplyContextAndCompaction(t *testing.T) {
	c := agent.Context{Messages: []agent.Message{{ID: 9, MessageID: 44, UserID: 7, Role: "user", Text: "Что на фото?", MediaText: "Красный велосипед у кирпичной стены."}}}
	for name, text := range map[string]string{
		"reply":      modelContext(c),
		"compaction": func() string { text, _, _, _, _ := memoryInput(c, 100, 40, 90000); return text }(),
	} {
		if !strings.Contains(text, "Красный велосипед у кирпичной стены.") {
			t.Fatalf("image description missing from %s input: %s", name, text)
		}
		if !strings.Contains(text, "[attachment description: Красный велосипед") {
			t.Fatalf("image description is not safely labelled in %s input: %s", name, text)
		}
	}
}

func TestModelContextTreatsReactionsAsPassiveFeedback(t *testing.T) {
	c := agent.Context{Reactions: []agent.MessageReaction{{MessageID: 44, ActorType: "user", ActorID: 7, ActorName: "Ada", ActorUsername: "ada", Type: "emoji", Value: "👍", Count: 1, MessageText: "The deployment is complete."}}}
	for name, text := range map[string]string{
		"reply":      modelContext(c),
		"compaction": func() string { text, _, _, _, _ := memoryInput(c, 100, 40, 90000); return text }(),
	} {
		for _, want := range []string{"bot_message_id=44", "Ada @ada", "👍", "The deployment is complete."} {
			if !strings.Contains(text, want) {
				t.Fatalf("reaction context missing %q from %s input: %s", want, name, text)
			}
		}
	}
}

// A picture posted in a group without addressing the bot is described by a
// background job; the description reaches later prompts and compaction.
func TestUnaddressedImageIsDescribed(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	ctx := context.Background()
	m := &visionFixture{}
	sender := &mediaSender{}
	e.Model = m
	e.Bots[1] = sender
	in := agent.Incoming{Scope: scope, MessageID: 1, UpdateID: 1, UserID: 8, ChatType: "supergroup", Title: "group", Text: "[Attachment: image]", Respond: false, SentAt: time.Now(), Attachments: []agent.Attachment{{Kind: "image", FileID: "file"}}}
	if err := e.DB.Agent().Accept(ctx, in); err != nil {
		t.Fatal(err)
	}
	job := take(t, e, "media")
	if err := e.Describe(ctx, *job); err != nil {
		t.Fatal(err)
	}
	if sender.fetches != 1 || m.calls != 1 || sender.calls != 0 {
		t.Fatalf("fetch/model/send = %d/%d/%d", sender.fetches, m.calls, sender.calls)
	}
	if err := e.Describe(ctx, *job); err != nil || sender.fetches != 1 {
		t.Fatal("retry repeated the description", err)
	}
	c, err := e.DB.Agent().Context(ctx, scope, 0, 10)
	if err != nil || len(c.Messages) != 1 || c.Messages[0].MediaText != "A red square\n" {
		t.Fatalf("description not persisted: %+v %v", c.Messages, err)
	}
	// Text-only unaddressed messages do not create media jobs.
	accept(t, e, scope, 2, "just text", false)
	if next, err := e.DB.Queue().Claim(ctx, []string{"media"}, time.Minute); err != nil || next != nil {
		t.Fatal("media job for a text message")
	}
}
