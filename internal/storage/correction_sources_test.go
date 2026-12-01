package storage

import (
	"context"
	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/config"
	"testing"
	"time"
)

func TestCorrectionSourceMigrationAndScope(t *testing.T) {
	for _, driver := range []config.Driver{config.SQLite, config.Postgres} {
		t.Run(string(driver), func(t *testing.T) {
			db, _ := databasesAtVersion(t, driver, 44)
			ctx := context.Background()
			if err := db.orm.Exec(`INSERT INTO behavior_corrections(agent_id,bot_id,chat_id,text,status,created_at,updated_at) VALUES ('test',1,100,'Legacy rule','pending',1,1)`).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			scope := chat.Scope{AgentID: "test", BotID: 1, ChatID: 100, ThreadID: 42}
			if err := db.Agent().Accept(ctx, agent.Incoming{Scope: scope, UpdateID: 1, MessageID: 7, UserID: 1, Text: "evidence", SentAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := db.Agent().ApplyReviewOperations(ctx, scope, []agent.ReviewOperation{{Action: "add", Text: "New rule", SourceMessageID: 7}}); err != nil {
				t.Fatal(err)
			}
			rules, err := db.Agent().Corrections(ctx, scope, "")
			if err != nil || len(rules) != 2 {
				t.Fatalf("%+v %v", rules, err)
			}
			if rules[0].SourceMessageID != 7 || rules[0].SourceThreadID != 42 || rules[1].SourceMessageID != 0 {
				t.Fatalf("sources: %+v", rules)
			}
			if err := db.Agent().ApplyReviewOperations(ctx, scope, []agent.ReviewOperation{{Action: "replace", ID: rules[0].ID, Text: "Changed without evidence"}}); err != nil {
				t.Fatal(err)
			}
			updated, _ := db.Agent().Corrections(ctx, scope, "")
			if updated[0].SourceMessageID != 0 {
				t.Fatal("replace retained stale evidence")
			}
			other := scope
			other.ChatID = 101
			if err := db.Agent().Accept(ctx, agent.Incoming{Scope: other, UpdateID: 2, MessageID: 8, UserID: 1, Text: "unrelated", SentAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if err := db.Agent().ProposeCorrections(ctx, other, []agent.Correction{{Text: "Other bot rule", SourceMessageID: 7}}); err != nil {
				t.Fatal(err)
			}
			otherBot := scope
			otherBot.BotID = 2
			if id, _, err := db.Agent().correctionSource(ctx, otherBot, 7); err != nil || id != 0 {
				t.Fatalf("cross-bot source: %d %v", id, err)
			}
			foreign, err := db.Agent().Corrections(ctx, other, "")
			if err != nil || len(foreign) != 1 || foreign[0].SourceMessageID != 0 {
				t.Fatalf("cross-chat evidence: %+v %v", foreign, err)
			}
		})
	}
}
