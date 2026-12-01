package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/maniack/tgaia/internal/chat"
)

// JobDetail contains persisted evidence only. Attempt logs and raw model errors
// are not stored; do not imply that this is a complete execution trace.
type JobDetail struct {
	Job        map[string]any   `json:"job"`
	Source     []map[string]any `json:"source"`
	Tools      []map[string]any `json:"tools"`
	Deliveries []map[string]any `json:"deliveries"`
}

func (a *AgentStore) AdminJobDetail(ctx context.Context, id int64) (JobDetail, error) {
	d := JobDetail{Source: []map[string]any{}, Tools: []map[string]any{}, Deliveries: []map[string]any{}}
	rows := []map[string]any{}
	err := a.db.WithContext(ctx).Raw(`SELECT j.id,j.agent_id,j.bot_id,j.chat_id,j.thread_id,j.kind,j.status,j.attempts,j.max_attempts,j.failure_class,j.phase,j.payload,j.created_at,j.updated_at,j.available_at,c.title AS chat_title FROM queue_jobs j LEFT JOIN chat_directory c ON c.agent_id=j.agent_id AND c.bot_id=j.bot_id AND c.chat_id=j.chat_id WHERE j.id=?`, id).Scan(&rows).Error
	if err != nil || len(rows) != 1 {
		return d, errors.New("job unavailable")
	}
	d.Job = rows[0]
	var payload struct {
		MessageID int64 `json:"message_id"`
	}
	_ = json.Unmarshal([]byte(fmt.Sprint(d.Job["payload"])), &payload)
	if payload.MessageID != 0 {
		err = a.db.WithContext(ctx).Raw(`SELECT message_id,role,text,sent_at FROM conversation_messages WHERE agent_id=? AND bot_id=? AND chat_id=? AND message_id=?`, d.Job["agent_id"], d.Job["bot_id"], d.Job["chat_id"], payload.MessageID).Scan(&d.Source).Error
		if err != nil {
			return d, err
		}
	}
	err = a.db.WithContext(ctx).Raw(`SELECT t.step,t.request,t.state,t.result,r.action AS resolution FROM tool_steps t LEFT JOIN outcome_resolutions r ON r.job_id=t.job_id AND r.target=t.step WHERE t.job_id=? AND t.step LIKE 'call:%' ORDER BY t.step`, id).Scan(&d.Tools).Error
	if err != nil {
		return d, err
	}
	err = a.db.WithContext(ctx).Raw(`SELECT d.job_id,d.part,d.text,d.state,d.message_id,j.kind,r.action AS resolution FROM outbound_deliveries d JOIN queue_jobs j ON j.id=d.job_id LEFT JOIN outcome_resolutions r ON r.job_id=d.job_id AND r.target=('delivery:' || CAST(d.part AS TEXT)) WHERE j.id=? OR (j.agent_id=? AND j.bot_id=? AND j.chat_id=? AND j.kind='failure_notice' AND j.dedupe_key=?) ORDER BY d.job_id,d.part`, id, d.Job["agent_id"], d.Job["bot_id"], d.Job["chat_id"], fmt.Sprintf("failure:%d", id)).Scan(&d.Deliveries).Error
	return d, err
}

func (a *AgentStore) AdminSourceMessage(ctx context.Context, scope chat.Scope, messageID int64) ([]map[string]any, error) {
	rows := []map[string]any{}
	if !scope.Valid() {
		return rows, errors.New("invalid scope")
	}
	err := a.db.WithContext(ctx).Raw(`SELECT message_id,role,text,sent_at FROM conversation_messages WHERE agent_id=? AND bot_id=? AND chat_id=? AND thread_id=? AND message_id=?`, scope.AgentID, scope.BotID, scope.ChatID, scope.ThreadID, messageID).Scan(&rows).Error
	return rows, err
}
