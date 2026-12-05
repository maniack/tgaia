package storage

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/config"
)

func TestAdminPaginationAndResolution(t *testing.T) {
	for _, driver := range []config.Driver{config.SQLite, config.Postgres} {
		t.Run(string(driver), func(t *testing.T) {
			db, peer := databasesAtVersion(t, driver, 47)
			ctx := context.Background()
			sc := chat.Scope{AgentID: "test", BotID: 1, ChatID: 100}
			for i := int64(1); i <= 125; i++ {
				if err := db.Agent().Accept(ctx, agent.Incoming{Scope: sc, UpdateID: i, MessageID: i, UserID: i, Text: fmt.Sprint(i), SentAt: time.Now(), Respond: i == 1}); err != nil {
					t.Fatal(err)
				}
			}
			for _, kind := range []string{"history", "users"} {
				cursor := ""
				seen := map[string]bool{}
				n := 0
				for {
					p, err := db.Agent().AdminPage(ctx, kind, cursor, 17, sc)
					if err != nil {
						t.Fatal(err)
					}
					for _, row := range p.Items {
						key := fmt.Sprint(row["user_id"])
						if seen[key] {
							t.Fatal("duplicate cursor row")
						}
						seen[key] = true
						n++
					}
					if p.Next == "" {
						break
					}
					cursor = p.Next
				}
				if n != 125 {
					t.Fatalf("%s got %d", kind, n)
				}
			}
			p, err := db.Agent().AdminPage(ctx, "history", "", 10, sc)
			if err != nil {
				t.Fatal(err)
			}
			other := sc
			other.ChatID = 101
			if _, err = db.Agent().AdminPage(ctx, "history", p.Next, 10, other); err == nil {
				t.Fatal("cross-scope cursor accepted")
			}
			for _, kind := range []string{"bots", "chats", "tasks", "deliveries", "tools"} {
				if _, err = db.Agent().AdminPage(ctx, kind, "", 10, chat.Scope{}); err != nil {
					t.Fatal(kind, err)
				}
			}
			job, err := db.Queue().Claim(ctx, []string{"respond"}, time.Minute)
			if err != nil || job == nil {
				t.Fatal(err)
			}
			if _, err = db.Agent().BeginSend(ctx, *job, 0, "reply"); err != nil {
				t.Fatal(err)
			}
			if err = db.Agent().MarkUncertain(ctx, job.ID, 0); err != nil {
				t.Fatal(err)
			}
			resolution := Resolution{JobID: job.ID, Target: "delivery:0", Version: 2, Action: "confirm", MessageID: 999, SentAt: time.Now().UnixMilli(), Reason: "Verified Telegram receipt"}
			if err = peer.Agent().ResolveOutcome(ctx, resolution, "admin"); !errors.Is(err, ErrResolutionConflict) {
				t.Fatal("active worker not protected", err)
			}
			if err = db.Queue().Complete(ctx, job.Receipt); err != nil {
				t.Fatal(err)
			}
			bad := resolution
			bad.Version = 1
			if err = peer.Agent().ResolveOutcome(ctx, bad, "admin"); !errors.Is(err, ErrResolutionConflict) {
				t.Fatal("stale version accepted", err)
			}
			if err = peer.Agent().ResolveOutcome(ctx, resolution, "admin"); err != nil {
				t.Fatal(err)
			}
			if err = peer.Agent().ResolveOutcome(ctx, resolution, "admin"); !errors.Is(err, ErrResolutionConflict) {
				t.Fatal("double resolution", err)
			}
			if err = db.Agent().Sent(ctx, *job, 0, "stale worker", 998, time.Now()); err == nil {
				t.Fatal("stale worker wrote receipt")
			}
			history, err := db.Agent().AdminPage(ctx, "history", "", 1, sc)
			if err != nil || fmt.Sprint(history.Items[0]["message_id"]) != "999" {
				t.Fatal("receipt missing", err)
			}
			var count int64
			db.orm.Table("outcome_resolutions").Where("subject='admin'").Count(&count)
			if count != 1 {
				t.Fatal("audit missing")
			}
			job, err = db.Queue().Claim(ctx, []string{"respond"}, time.Minute)
			if err != nil || job == nil {
				t.Fatal("remaining response not resumed", err)
			}
			if fresh, err := db.Agent().BeginSend(ctx, *job, 0, "reply"); err != nil || fresh {
				t.Fatal("resolved delivery can resend", err)
			}
			if _, err = db.Agent().StartTool(ctx, *job, "call:0:0", `{"name":"test"}`); err != nil {
				t.Fatal(err)
			}
			if err = db.Queue().Complete(ctx, job.Receipt); err != nil {
				t.Fatal(err)
			}
			if err = peer.Agent().ResolveOutcome(ctx, Resolution{JobID: job.ID, Target: "call:0:0", Version: 1, Action: "dismiss", Reason: "No reliable external receipt"}, "admin"); err != nil {
				t.Fatal(err)
			}
			step, err := db.Agent().ToolStep(ctx, job.ID, "call:0:0")
			if err != nil || step.State != "uncertain" {
				t.Fatal("dismissed tool can resume external effects", err)
			}
		})
	}
}

func TestAdminConversationListUsesForumState(t *testing.T) {
	for _, driver := range []config.Driver{config.SQLite, config.Postgres} {
		t.Run(string(driver), func(t *testing.T) {
			db, _ := databasesAtVersion(t, driver, 40)
			ctx := context.Background()
			ordinary := chat.Scope{AgentID: "test", BotID: 1, ChatID: 300}
			if err := db.Agent().Accept(ctx, agent.Incoming{Scope: ordinary, UpdateID: 1000, MessageID: 1, UserID: 7, Title: "ordinary", ChatType: "supergroup", Text: "root", SentAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := db.orm.Exec("INSERT INTO chat_topics(agent_id,bot_id,chat_id,thread_id) VALUES ('test',1,300,99)").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.orm.Exec("INSERT INTO conversation_messages(agent_id,bot_id,chat_id,thread_id,message_id,user_id,role,text,sent_at) VALUES ('test',1,300,99,2,7,'user','legacy reply thread',?)", time.Now().UnixMilli()).Error; err != nil {
				t.Fatal(err)
			}
			forum := chat.Scope{AgentID: "test", BotID: 1, ChatID: 301, ThreadID: 77}
			if err := db.Agent().Accept(ctx, agent.Incoming{Scope: forum, UpdateID: 1001, MessageID: 1, UserID: 7, Title: "forum", ChatType: "supergroup", IsForum: true, Text: "topic", SentAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			chats, err := db.Agent().AdminPage(ctx, "chats", "", 20, chat.Scope{})
			if err != nil {
				t.Fatal(err)
			}
			counts := map[string]int{}
			forumTopic := ""
			for _, row := range chats.Items {
				counts[fmt.Sprint(row["chat_id"])]++
				if fmt.Sprint(row["chat_id"]) == "301" {
					forumTopic = fmt.Sprint(row["thread_id"])
				}
			}
			if counts["300"] != 1 || counts["301"] != 1 || forumTopic != "77" {
				t.Fatalf("unexpected conversation rows: %#v", counts)
			}
			history, err := db.Agent().AdminPage(ctx, "history", "", 20, ordinary)
			if err != nil || len(history.Items) != 2 {
				t.Fatalf("ordinary group history not merged: rows=%d err=%v", len(history.Items), err)
			}
		})
	}
}

func TestConversationPaginationKeepsBotScopesTogether(t *testing.T) {
	for _, driver := range []config.Driver{config.SQLite, config.Postgres} {
		t.Run(string(driver), func(t *testing.T) {
			db, _ := databasesAtVersion(t, driver, 40)
			ctx := context.Background()
			if _, err := db.Bots().Register(ctx, "test", 4, "SECOND_TOKEN"); err != nil {
				t.Fatal(err)
			}
			botIDs := []int64{1, 4}
			for _, botID := range botIDs {
				for _, chatID := range []int64{100, 200, 300} {
					sc := chat.Scope{AgentID: "test", BotID: botID, ChatID: chatID}
					if err := db.Agent().Accept(ctx, agent.Incoming{Scope: sc, UpdateID: chatID, MessageID: chatID, UserID: 7, Text: fmt.Sprintf("bot %d", botID), SentAt: time.Now()}); err != nil {
						t.Fatal(err)
					}
				}
			}
			cursor := ""
			for _, chatID := range []int64{100, 200, 300} {
				page, err := db.Agent().AdminPage(ctx, "chats", cursor, 1, chat.Scope{})
				if err != nil {
					t.Fatal(err)
				}
				if len(page.Items) != 2 {
					t.Fatalf("expected both bots on one page, got %v", page.Items)
				}
				for i, row := range page.Items {
					if fmt.Sprint(row["chat_id"]) != fmt.Sprint(chatID) || fmt.Sprint(row["bot_id"]) != fmt.Sprint(botIDs[i]) {
						t.Fatalf("wrong scope: %v", row)
					}
					history, err := db.Agent().AdminPage(ctx, "history", "", 10, chat.Scope{AgentID: "test", BotID: botIDs[i], ChatID: chatID})
					if err != nil || len(history.Items) != 1 || history.Items[0]["text"] != fmt.Sprintf("bot %d", botIDs[i]) {
						t.Fatalf("mixed history: %v, %v", history, err)
					}
				}
				if (chatID == 300) != (page.Next == "") {
					t.Fatalf("wrong end of pagination: %v", page)
				}
				cursor = page.Next
			}
		})
	}
}
