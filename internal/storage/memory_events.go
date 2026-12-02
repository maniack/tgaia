package storage

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/queue"
)

// MemoryLineLimit bounds one memory line (bytes). Model output is clipped to
// the configured character limit before it gets here.
const MemoryLineLimit = 4000

// maxMemoryLines bounds how many lines one chat may hold; aging keeps real
// chats far below it.
const maxMemoryLines = 5000

// Seq ranges inside one through_id: compaction output uses 0..legacySeq-1,
// converted legacy lines legacySeq.., rollups rollupSeq+day number.
const (
	legacySeq = 500000
	rollupSeq = 1000000
)

type memoryRow struct {
	ID          int64  `gorm:"column:id"`
	Kind        string `gorm:"column:kind"`
	EventDate   string `gorm:"column:event_date"`
	Granularity string `gorm:"column:granularity"`
	Content     string `gorm:"column:content"`
	ThroughID   int64  `gorm:"column:through_id"`
	CreatedAt   int64  `gorm:"column:created_at"`
}

func (r memoryRow) event() agent.MemoryEvent {
	return agent.MemoryEvent{ID: r.ID, Kind: r.Kind, Date: r.EventDate, Granularity: r.Granularity, Content: r.Content, ThroughID: r.ThroughID, CreatedAt: r.CreatedAt}
}

// MemoryEvents returns a chat's memory lines: directives, then notes, then
// events oldest first.
func (a *AgentStore) MemoryEvents(ctx context.Context, s chat.Scope) ([]agent.MemoryEvent, error) {
	return memoryEvents(a.db.WithContext(ctx), s)
}

func memoryEvents(db *gorm.DB, s chat.Scope) ([]agent.MemoryEvent, error) {
	var rows []memoryRow
	err := memoryScoped(db.Table("memory_events"), s).
		Order("CASE kind WHEN 'directive' THEN 0 WHEN 'note' THEN 1 ELSE 2 END, event_date, through_id, seq").
		Limit(maxMemoryLines).Find(&rows).Error
	if err != nil {
		return nil, errors.New("reading memory failed")
	}
	out := make([]agent.MemoryEvent, len(rows))
	for i, r := range rows {
		out[i] = r.event()
	}
	return out, nil
}

func validMemoryLine(e agent.MemoryEvent) bool {
	if strings.TrimSpace(e.Content) == "" || len(e.Content) > MemoryLineLimit || !utf8.ValidString(e.Content) {
		return false
	}
	switch e.Kind {
	case agent.MemoryEventKind:
		return validDate(e.Date) && (e.Granularity == agent.GrainEvent || e.Granularity == agent.GrainDay || e.Granularity == agent.GrainWeek)
	case agent.MemoryDirective, agent.MemoryNote:
		return true
	}
	return false
}

func insertMemoryLine(tx *gorm.DB, s chat.Scope, e agent.MemoryEvent, through int64, seq int, now int64) error {
	grain, date := e.Granularity, e.Date
	if e.Kind != agent.MemoryEventKind {
		grain, date = agent.GrainEvent, ""
	}
	return tx.Exec(`INSERT INTO memory_events (agent_id,bot_id,chat_id,kind,event_date,granularity,content,through_id,seq,created_at)
 VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT (agent_id,bot_id,chat_id,through_id,seq) DO NOTHING`,
		s.AgentID, s.BotID, s.ChatID, e.Kind, date, grain, strings.TrimSpace(e.Content), through, seq, now).Error
}

// AppendMemory stores the lines one compaction produced and moves the chat's
// checkpoint from previous to through. Existing lines are never rewritten:
// remove may only delete directives and notes the model marked obsolete. A
// retried job inserts nothing twice (lines are keyed by through_id and
// position). Returns the chat's compaction count after this run.
func (a *AgentStore) AppendMemory(ctx context.Context, job queue.Job, previous, through int64, add []agent.MemoryEvent, remove []int64, revision ...int64) (int64, error) {
	if through <= previous || len(add) > legacySeq {
		return 0, errors.New("invalid memory append")
	}
	for _, e := range add {
		if !validMemoryLine(e) {
			return 0, errors.New("invalid memory line")
		}
	}
	var count int64
	err := a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := fence(tx, job); err != nil {
			return err
		}
		if len(revision) > 0 {
			current, err := (&AgentStore{db: tx}).MemoryRevision(ctx, job.Scope)
			if err != nil {
				return err
			}
			if current != revision[0] {
				return errors.New("memory changed during compaction")
			}
		}
		var existing struct {
			ThroughID int64
			Content   string
		}
		err := memoryScoped(tx.Table("memory_episodes"), job.Scope).Where("kind=? AND period_start=0", "background").Take(&existing).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("summary read failed")
		}
		if existing.ThroughID >= through {
			return nil
		}
		if existing.ThroughID != previous {
			return errors.New("summary checkpoint conflict")
		}
		if strings.TrimSpace(existing.Content) != "" {
			if err := convertLegacy(tx, job.Scope); err != nil {
				return err
			}
		}
		now := time.Now().UTC().UnixMilli()
		for i, e := range add {
			if err := insertMemoryLine(tx, job.Scope, e, through, i, now); err != nil {
				return errors.New("saving memory failed")
			}
		}
		if len(remove) > 0 {
			if err := memoryScoped(tx.Table("memory_events"), job.Scope).Where("id IN ? AND kind IN ?", remove, []string{agent.MemoryDirective, agent.MemoryNote}).Delete(&struct{}{}).Error; err != nil {
				return errors.New("removing memory failed")
			}
		}
		if err := tx.Exec(`INSERT INTO memory_episodes (agent_id,bot_id,chat_id,kind,period_start,through_id,content,created_at) VALUES (?,?,?,'background',0,?,'',?) ON CONFLICT (agent_id,bot_id,chat_id,kind,period_start) DO UPDATE SET through_id=excluded.through_id,content=''`, job.Scope.AgentID, job.Scope.BotID, job.Scope.ChatID, through, now).Error; err != nil {
			return errors.New("saving memory checkpoint failed")
		}
		if err := memoryScoped(tx.Table("memory_episodes"), job.Scope).Where("kind='session' AND through_id<=?", through).Delete(&struct{}{}).Error; err != nil {
			return errors.New("pruning session episodes failed")
		}
		var row struct{ CompactionCount int64 }
		if err := scoped(tx.Table("chat_directory"), job.Scope).Select("compaction_count").Take(&row).Error; err != nil {
			return errors.New("reading compaction count failed")
		}
		count = row.CompactionCount + 1
		// Behaviour reviews are due by messages absorbed, whichever compaction
		// (background or session) absorbed them; see ReviewPending.
		var absorbed int64
		if err := memoryScoped(tx.Table("conversation_messages"), job.Scope).Where("id>? AND id<=?", previous, through).Count(&absorbed).Error; err != nil {
			return errors.New("counting absorbed messages failed")
		}
		return scoped(tx.Table("chat_directory"), job.Scope).Updates(map[string]any{"compaction_count": count, "review_pending_messages": gorm.Expr("review_pending_messages+?", absorbed)}).Error
	})
	return count, err
}

// ReviewPending returns how many messages compaction absorbed since the last
// behaviour review was queued for the chat.
func (a *AgentStore) ReviewPending(ctx context.Context, s chat.Scope) (int64, error) {
	var row struct{ ReviewPendingMessages int64 }
	if err := scoped(a.db.WithContext(ctx).Table("chat_directory"), s).Select("review_pending_messages").Take(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, nil
		}
		return 0, errors.New("reading review progress failed")
	}
	return row.ReviewPendingMessages, nil
}

// ConsumeReview subtracts the messages a queued review covers. Messages a
// concurrent compaction added meanwhile stay counted for the next review.
func (a *AgentStore) ConsumeReview(ctx context.Context, s chat.Scope, messages int64) error {
	if messages <= 0 {
		return nil
	}
	return scoped(a.db.WithContext(ctx).Table("chat_directory"), s).Update("review_pending_messages", gorm.Expr("CASE WHEN review_pending_messages>? THEN review_pending_messages-? ELSE 0 END", messages, messages)).Error
}

// RollupMemory replaces the given events with one coarser line, in one
// transaction. Rollups use through_id 0 and a seq derived from their date and
// granularity, so a retried job (or a later rollup of the same period that
// includes the earlier one) rewrites the same row instead of adding another.
func (a *AgentStore) RollupMemory(ctx context.Context, job queue.Job, ids []int64, rollup agent.MemoryEvent) error {
	rollup.Kind = agent.MemoryEventKind
	if len(ids) == 0 || !validMemoryLine(rollup) || rollup.Granularity == agent.GrainEvent {
		return errors.New("invalid memory rollup")
	}
	day, _ := time.Parse(time.DateOnly, rollup.Date)
	seq := rollupSeq + int(day.Unix()/86400)
	if rollup.Granularity == agent.GrainWeek {
		seq += 100000
	}
	return a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := fence(tx, job); err != nil {
			return err
		}
		if err := memoryScoped(tx.Table("memory_events"), job.Scope).Where("id IN ? AND kind=?", ids, agent.MemoryEventKind).Delete(&struct{}{}).Error; err != nil {
			return errors.New("rolling up memory failed")
		}
		return tx.Exec(`INSERT INTO memory_events (agent_id,bot_id,chat_id,kind,event_date,granularity,content,through_id,seq,created_at)
 VALUES (?,?,?,'event',?,?,?,?,?,?) ON CONFLICT (agent_id,bot_id,chat_id,through_id,seq) DO UPDATE SET content=excluded.content,event_date=excluded.event_date,granularity=excluded.granularity`,
			job.Scope.AgentID, job.Scope.BotID, job.Scope.ChatID, rollup.Date, rollup.Granularity, strings.TrimSpace(rollup.Content), 0, seq, time.Now().UTC().UnixMilli()).Error
	})
}

// RegrainMemory marks a single event as a coarser rollup without rewriting
// it: a day or week that has only one line needs no summarising.
func (a *AgentStore) RegrainMemory(ctx context.Context, job queue.Job, id int64, date, granularity string) error {
	if !validDate(date) || (granularity != agent.GrainDay && granularity != agent.GrainWeek) {
		return errors.New("invalid memory regrain")
	}
	return a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := fence(tx, job); err != nil {
			return err
		}
		return memoryScoped(tx.Table("memory_events"), job.Scope).Where("id=? AND kind=?", id, agent.MemoryEventKind).
			Updates(map[string]any{"granularity": granularity, "event_date": date}).Error
	})
}

// PruneMemory deletes events dated before cutoff (YYYY-MM-DD). Directives and
// notes are kept regardless of age.
func (a *AgentStore) PruneMemory(ctx context.Context, s chat.Scope, cutoff string) (int64, error) {
	if !s.Valid() || !validDate(cutoff) {
		return 0, errors.New("invalid memory prune")
	}
	r := memoryScoped(a.db.WithContext(ctx).Table("memory_events"), s).Where("kind=? AND event_date<?", agent.MemoryEventKind, cutoff).Delete(&struct{}{})
	if r.Error != nil {
		return 0, errors.New("pruning memory failed")
	}
	return r.RowsAffected, nil
}

// AdminUpdateMemoryLine edits one line's text (and, for events, its date).
func (a *AgentStore) AdminUpdateMemoryLine(ctx context.Context, s chat.Scope, id int64, content, date string) error {
	content = strings.TrimSpace(content)
	if !s.Valid() || id <= 0 || content == "" || len(content) > MemoryLineLimit || (date != "" && !validDate(date)) {
		return errors.New("invalid memory line")
	}
	updates := map[string]any{"content": content}
	q := memoryScoped(a.db.WithContext(ctx).Table("memory_events"), s).Where("id=?", id)
	if date != "" {
		q = q.Where("kind=?", agent.MemoryEventKind)
		updates["event_date"] = date
	}
	r := q.Updates(updates)
	if r.Error != nil {
		return errors.New("updating memory failed")
	}
	if r.RowsAffected == 0 {
		return errors.New("memory line not found")
	}
	return nil
}

// AdminDeleteMemoryLine deletes one line.
func (a *AgentStore) AdminDeleteMemoryLine(ctx context.Context, s chat.Scope, id int64) error {
	if !s.Valid() || id <= 0 {
		return errors.New("invalid memory line")
	}
	r := memoryScoped(a.db.WithContext(ctx).Table("memory_events"), s).Where("id=?", id).Delete(&struct{}{})
	if r.Error != nil {
		return errors.New("deleting memory failed")
	}
	if r.RowsAffected == 0 {
		return errors.New("memory line not found")
	}
	return nil
}

// SearchMemoryLines returns lines whose text contains every word of query,
// newest first.
func (a *AgentStore) SearchMemoryLines(ctx context.Context, s chat.Scope, query string, limit int) ([]agent.MemoryEvent, error) {
	words := strings.Fields(strings.ToLower(query))
	if !s.Valid() || len(words) == 0 || limit < 1 || limit > 100 {
		return nil, errors.New("invalid memory search")
	}
	q := memoryScoped(a.db.WithContext(ctx).Table("memory_events"), s)
	for _, w := range words {
		q = q.Where("LOWER(content) LIKE ?", "%"+w+"%")
	}
	var rows []memoryRow
	if err := q.Order("event_date DESC, through_id DESC, seq DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, errors.New("memory search failed")
	}
	out := make([]agent.MemoryEvent, len(rows))
	for i, r := range rows {
		out[i] = r.event()
	}
	return out, nil
}

// ConvertLegacyMemory cuts every chat's legacy summary and session episodes
// into memory lines. It is idempotent: converted content is cleared in the
// same transaction. It returns the number of chats converted.
func (a *AgentStore) ConvertLegacyMemory(ctx context.Context) (int, error) {
	var scopes []struct {
		AgentID string
		BotID   int64
		ChatID  int64
	}
	err := a.db.WithContext(ctx).Raw(`SELECT DISTINCT agent_id,bot_id,chat_id FROM memory_episodes
 WHERE (kind='background' AND content<>'') OR kind='session'`).Scan(&scopes).Error
	if err != nil {
		return 0, errors.New("listing legacy memory failed")
	}
	converted := 0
	for _, sc := range scopes {
		s := chat.Scope{AgentID: sc.AgentID, BotID: sc.BotID, ChatID: sc.ChatID}
		if err := a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return convertLegacy(tx, s) }); err != nil {
			return converted, err
		}
		converted++
	}
	return converted, nil
}

// convertLegacy converts one chat inside tx.
func convertLegacy(tx *gorm.DB, s chat.Scope) error {
	type episode struct {
		Kind      string
		ThroughID int64
		Content   string
		CreatedAt int64
	}
	var rows []episode
	if err := memoryScoped(tx.Table("memory_episodes"), s).Where("(kind='background' AND content<>'') OR kind='session'").
		Order("CASE kind WHEN 'background' THEN 0 ELSE 1 END, through_id").Find(&rows).Error; err != nil {
		return errors.New("reading legacy memory failed")
	}
	now := time.Now().UTC().UnixMilli()
	for _, row := range rows {
		fallback := time.UnixMilli(row.CreatedAt).UTC().Format(time.DateOnly)
		if row.CreatedAt == 0 {
			fallback = time.UnixMilli(now).UTC().Format(time.DateOnly)
		}
		for i, line := range ParseLegacyMemory(row.Content, fallback) {
			if len(line.Content) > MemoryLineLimit {
				line.Content = line.Content[:MemoryLineLimit]
				for !utf8.ValidString(line.Content) {
					line.Content = line.Content[:len(line.Content)-1]
				}
			}
			if !validMemoryLine(line) {
				continue
			}
			if err := insertMemoryLine(tx, s, line, row.ThroughID, legacySeq+i, now); err != nil {
				return errors.New("converting legacy memory failed")
			}
		}
	}
	if err := memoryScoped(tx.Table("memory_episodes"), s).Where("kind='background'").Update("content", "").Error; err != nil {
		return errors.New("clearing legacy summary failed")
	}
	// Session episodes are absorbed: their checkpoint moves into the
	// background row so their messages are not compacted again.
	var maxSession int64
	if err := memoryScoped(tx.Table("memory_episodes"), s).Where("kind='session'").Select("COALESCE(MAX(through_id),0)").Scan(&maxSession).Error; err != nil {
		return errors.New("reading session checkpoint failed")
	}
	if maxSession > 0 {
		if err := tx.Exec(`INSERT INTO memory_episodes (agent_id,bot_id,chat_id,kind,period_start,through_id,content,created_at) VALUES (?,?,?,'background',0,?,'',?) ON CONFLICT (agent_id,bot_id,chat_id,kind,period_start) DO UPDATE SET through_id=CASE WHEN memory_episodes.through_id>excluded.through_id THEN memory_episodes.through_id ELSE excluded.through_id END`, s.AgentID, s.BotID, s.ChatID, maxSession, now).Error; err != nil {
			return errors.New("moving session checkpoint failed")
		}
	}
	return memoryScoped(tx.Table("memory_episodes"), s).Where("kind='session'").Delete(&struct{}{}).Error
}
