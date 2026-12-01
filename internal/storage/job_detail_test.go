package storage

import (
	"context"
	"fmt"
	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/config"
	"github.com/maniack/tgaia/internal/queue"
	"testing"
	"time"
)

func TestJobDiagnosticsAndGlobalFilters(t *testing.T) {
	for _, driver := range []config.Driver{config.SQLite, config.Postgres} {
		t.Run(string(driver), func(t *testing.T) {
			db, _ := databasesAtVersion(t, driver, 40)
			ctx := context.Background()
			sc := chat.Scope{AgentID: "test", BotID: 1, ChatID: 100}
			if err := db.Agent().Accept(ctx, agent.Incoming{Scope: sc, UpdateID: 1, MessageID: 7, UserID: 1, Text: "original request", SentAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 5; i++ {
				if _, err := db.Queue().Enqueue(ctx, queue.Input{Scope: sc, Key: fmt.Sprintf("job-%d", i), Kind: "respond", Payload: []byte(`{"message_id":7}`), MaxAttempts: 3}); err != nil {
					t.Fatal(err)
				}
			}
			var ids []int64
			db.orm.Table("queue_jobs").Order("id").Pluck("id", &ids)
			if len(ids) != 5 {
				t.Fatalf("jobs: %v", ids)
			}
			for _, id := range ids[:2] {
				if err := db.orm.Exec("UPDATE queue_jobs SET status='dead',failure_class='llm_invalid',attempts=1 WHERE id=?", id).Error; err != nil {
					t.Fatal(err)
				}
			}
			p, err := db.Agent().AdminPage(ctx, "jobs", "", 1, chat.Scope{}, JobFilter{Status: "dead"})
			if err != nil || len(p.Items) != 1 || p.Next == "" {
				t.Fatalf("page: %+v %v", p, err)
			}
			second, err := db.Agent().AdminPage(ctx, "jobs", p.Next, 1, chat.Scope{}, JobFilter{Status: "dead"})
			if err != nil || len(second.Items) != 1 || fmt.Sprint(p.Items[0]["id"]) == fmt.Sprint(second.Items[0]["id"]) {
				t.Fatalf("second: %+v %v", second, err)
			}
			if _, err := db.Agent().AdminPage(ctx, "jobs", p.Next, 1, chat.Scope{}, JobFilter{Status: "completed"}); err == nil {
				t.Fatal("accepted cursor from different filter")
			}
			id := ids[0]
			if err := db.orm.Exec(`INSERT INTO tool_steps(job_id,step,request,state,result) VALUES (?,'call:0','{"name":"lookup"}','completed','ok')`, id).Error; err != nil {
				t.Fatal(err)
			}
			if _, err := db.Queue().Enqueue(ctx, queue.Input{Scope: sc, Key: fmt.Sprintf("failure:%d", id), Kind: "failure_notice", Payload: []byte(`{}`), MaxAttempts: 3}); err != nil {
				t.Fatal(err)
			}
			var notice int64
			db.orm.Table("queue_jobs").Where("kind='failure_notice'").Pluck("id", &notice)
			if err := db.orm.Exec(`INSERT INTO outbound_deliveries(job_id,part,state,text,message_id) VALUES (?,0,'sent','failure notification',8)`, notice).Error; err != nil {
				t.Fatal(err)
			}
			detail, err := db.Agent().AdminJobDetail(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if len(detail.Source) != 1 || detail.Source[0]["text"] != "original request" || len(detail.Tools) != 1 || len(detail.Deliveries) != 1 {
				t.Fatalf("detail: %+v", detail)
			}
			if _, ok := detail.Job["lease_token"]; ok {
				t.Fatal("lease token exposed")
			}
			if _, err := db.Agent().AdminJobDetail(ctx, -1); err == nil {
				t.Fatal("missing job accepted")
			}
		})
	}
}

func TestWorkspaceListsAndSources(t *testing.T) {
	db, _ := databasesAtVersion(t, config.SQLite, 40)
	ctx := context.Background()
	sc := chat.Scope{AgentID: "test", BotID: 1, ChatID: 100}
	for i := int64(1); i <= 3; i++ {
		if err := db.Agent().Accept(ctx, agent.Incoming{Scope: sc, UpdateID: i, MessageID: i, UserID: i, Name: fmt.Sprintf("Person %d", i), IsBot: i == 3, Text: "source", SentAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := db.Agent().AdminPage(ctx, "users", "", 1, chat.Scope{}, JobFilter{Query: "Person 3", ActorType: "bot"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("filtered users: %+v %v", page, err)
	}
	page, err = db.Agent().AdminPage(ctx, "users", "", 10, chat.Scope{}, JobFilter{Query: "Person 3", ActorType: "human"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("human filter: %+v %v", page, err)
	}
	rows, err := db.Agent().AdminSourceMessage(ctx, sc, 1)
	if err != nil || len(rows) != 1 {
		t.Fatalf("source: %v %v", rows, err)
	}
	other := sc
	other.ChatID = 200
	rows, err = db.Agent().AdminSourceMessage(ctx, other, 1)
	if err != nil || len(rows) != 0 {
		t.Fatal("source crossed chat boundary")
	}
	// The task ID contains LIKE metacharacters; matching must still be exact.
	if err := db.orm.Exec(`INSERT INTO scheduled_tasks(id,agent_id,bot_id,chat_id,thread_id,user_id,prompt,run_at,interval_ms,active,version) VALUES ('task_%','test',1,100,0,1,'test',1000,0,TRUE,1)`).Error; err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"task:task_%:1:1000", "task:task_XX:1:1000"} {
		if _, err := db.Queue().Enqueue(ctx, queue.Input{Scope: sc, Key: key, Kind: "respond", Payload: []byte(`{}`), MaxAttempts: 3}); err != nil {
			t.Fatal(err)
		}
	}
	page, err = db.Agent().AdminPage(ctx, "tasks", "", 10, sc)
	if err != nil || len(page.Items) != 1 || page.Items[0]["last_job_id"] == nil {
		t.Fatalf("task run: %+v %v", page, err)
	}
	var expected int64
	db.orm.Table("queue_jobs").Where("dedupe_key=?", "task:task_%:1:1000").Pluck("id", &expected)
	if fmt.Sprint(page.Items[0]["last_job_id"]) != fmt.Sprint(expected) {
		t.Fatal("task matched another task's run")
	}
}
