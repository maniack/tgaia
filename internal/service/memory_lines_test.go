package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/queue"
)

func TestMemoryLinesClampDatesAndClip(t *testing.T) {
	r := turnResult{Name: toolMemoryCompaction, Arguments: `{"events":[{"date":"2020-01-01","text":"too early"},{"date":"2026-11-29","text":"in range"},{"date":"2027-05-05","text":"future"},{"date":"nope","text":"bad"},{"date":"2026-11-29","text":"  "}],"directives":["Отвечай кратко"],"notes":["` + strings.Repeat("я", 30) + `"],"remove":[3]}`}
	lines, remove, source, err := memoryLines(r, 10, "2026-11-28", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	dates := []string{}
	for _, l := range lines {
		if l.Kind == agent.MemoryEventKind {
			dates = append(dates, l.Date)
		}
	}
	if strings.Join(dates, ",") != "2026-11-28,2026-11-29,2026-11-30,2026-11-30" {
		t.Fatalf("dates %v", dates)
	}
	if len(remove) != 1 || remove[0] != 3 || len(lines) != 6 || source != "tool" {
		t.Fatalf("lines %+v remove %v", lines, remove)
	}
	if n := len([]rune(lines[5].Content)); n != 10 {
		t.Fatalf("note not clipped: %d runes", n)
	}
	// Prose instead of the tool still becomes one event, dated to the batch.
	lines, _, source, err = memoryLines(turnResult{Prose: "обсудили релиз"}, 100, "2026-11-28", "2026-11-30")
	if err != nil || len(lines) != 1 || lines[0].Date != "2026-11-30" || source != "prose_fallback" {
		t.Fatalf("prose: %+v %v", lines, err)
	}
}

// Models copy shapes from the prompt: IDs as "#12", directives as {text}. A
// single odd field must not cost the whole batch.
func TestMemoryLinesTolerateShapes(t *testing.T) {
	r := turnResult{Name: toolMemoryCompaction, Arguments: `{"events":[{"date":"2026-11-29","text":"релиз"}],"directives":[{"text":"Отвечай кратко"}],"notes":["Петя дежурит", {"content":"Бэкап в 3:00"}],"remove":["#12", 7, "[#9]", "x"]}`}
	lines, remove, _, err := memoryLines(r, 100, "2026-11-28", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 4 || lines[1].Content != "Отвечай кратко" || lines[3].Content != "Бэкап в 3:00" {
		t.Fatalf("lines %+v", lines)
	}
	if fmt.Sprint(remove) != "[12 7 9]" {
		t.Fatalf("remove %v", remove)
	}
	// What cannot be read is reported with the decoder's reason as detail.
	_, _, _, err = memoryLines(turnResult{Name: toolMemoryCompaction, Arguments: `{"events":"oops"}`}, 100, "2026-11-28", "2026-11-30")
	if class, _ := queue.Classify(err); class != "llm_invalid" || !strings.Contains(queue.Detail(err), "invalid_args") {
		t.Fatalf("err %v class %q detail %q", err, class, queue.Detail(err))
	}
}

func TestRenderMemoryDropsOldestFirst(t *testing.T) {
	var lines []agent.MemoryEvent
	lines = append(lines, agent.MemoryEvent{ID: 1, Kind: agent.MemoryDirective, Content: "Отвечай по-русски"})
	for d := 1; d <= 30; d++ {
		lines = append(lines, agent.MemoryEvent{ID: int64(d + 1), Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: fmt.Sprintf("2026-11-%02d", d), Content: "событие"})
	}
	lines = append(lines, agent.MemoryEvent{ID: 99, Kind: agent.MemoryEventKind, Granularity: agent.GrainWeek, Date: "2026-10-05", Content: "старая неделя"})
	out := renderMemory(lines, 200, false)
	if !strings.Contains(out, "- Отвечай по-русски") || !strings.Contains(out, "2026-11-30: событие") {
		t.Fatalf("newest or directive missing:\n%s", out)
	}
	if strings.Contains(out, "2026-11-01") || strings.Contains(out, "старая неделя") || !strings.Contains(out, "older events not shown") {
		t.Fatalf("oldest not dropped:\n%s", out)
	}
	if i, j := strings.Index(out, "2026-11-29"), strings.Index(out, "2026-11-30"); i < 0 || i > j {
		t.Fatalf("timeline not chronological:\n%s", out)
	}
	full := renderMemory(lines, 100000, true)
	if !strings.Contains(full, "2026-10-05 (week of): старая неделя") || !strings.Contains(full, "- [#1] Отвечай по-русски") {
		t.Fatalf("full render:\n%s", full)
	}
}

var regexpTimestamp = regexp.MustCompile(`\n[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2} \[user message_id=`)

// compactionModel cuts off memory compactions over more than limit messages.
type compactionModel struct {
	testModel
	limit   int
	batches []int
	rollups int
}

func (m *compactionModel) CompleteTools(ctx context.Context, in []llm.Message, specs []llm.Tool) (llm.Message, error) {
	for _, spec := range specs {
		switch spec.Function.Name {
		case toolMemoryCompaction:
			n := strings.Count(in[1].Content, "[user message_id=")
			if n > 0 && !regexpTimestamp.MatchString(in[1].Content) {
				return llm.Message{}, errors.New("compaction messages carry no timestamp")
			}
			m.batches = append(m.batches, n)
			if n > m.limit {
				return llm.Message{}, queue.Fail(llm.ClassTruncated, true, errors.New("model output truncated by token limit"))
			}
			day := time.Now().UTC().Format(time.DateOnly)
			return call("a", toolMemoryCompaction, fmt.Sprintf(`{"events":[{"date":%q,"text":"батч из %d сообщений"}]}`, day, n)), nil
		case toolMemoryRollup:
			m.rollups++
			return call("r", toolMemoryRollup, `{"text":"итог периода"}`), nil
		}
	}
	return m.testModel.CompleteTools(ctx, in, specs)
}

func TestCompactionHalvesBatchOnTruncation(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	m := &compactionModel{limit: 3}
	e.Model = m
	ctx := context.Background()
	for i := int64(1); i <= 12; i++ {
		accept(t, e, scope, i, "сообщение", false)
	}
	if err := e.DB.Agent().Tick(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	job := take(t, e, "compact")
	if err := e.CompactBackground(ctx, *job); err != nil {
		t.Fatal(err)
	}
	// 12 is cut off, so is 6; 3 fits. Each size is tried once more without
	// thinking by the agent loop before the batch is halved.
	var sizes []int
	for _, n := range m.batches {
		if len(sizes) == 0 || sizes[len(sizes)-1] != n {
			sizes = append(sizes, n)
		}
	}
	if fmt.Sprint(sizes) != "[12 6 3]" {
		t.Fatalf("batch sizes %v", m.batches)
	}
	c, err := e.DB.Agent().Context(ctx, scope, 0, 200)
	if err != nil || len(c.Memory) != 1 || !strings.Contains(c.Memory[0].Content, "3 сообщений") || len(c.Messages) != 9 {
		t.Fatalf("memory %+v, %d messages left", c.Memory, len(c.Messages))
	}
}

func TestAgingRollsUpDaysAndWeeks(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	m := &compactionModel{limit: 1000}
	e.Model = m
	e.Config.MemoryRetention = 0
	ctx := context.Background()
	accept(t, e, scope, 1, "сообщение", false)
	if err := e.DB.Agent().Tick(ctx, time.Hour); err != nil {
		t.Fatal(err)
	}
	job := take(t, e, "compact")
	day := func(daysAgo int) string { return time.Now().UTC().AddDate(0, 0, -daysAgo).Format(time.DateOnly) }
	old := day(10)
	lines := []agent.MemoryEvent{
		{Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: old, Content: "утро"},
		{Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: old, Content: "вечер"},
		{Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: day(12), Content: "одинокое событие"},
		{Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: day(60), Content: "давно"},
		{Kind: agent.MemoryEventKind, Granularity: agent.GrainDay, Date: day(61), Content: "давний день"},
		{Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: day(1), Content: "вчера"},
		{Kind: agent.MemoryDirective, Content: "Отвечай кратко"},
	}
	if _, err := e.DB.Agent().AppendMemory(ctx, *job, 0, 1, lines, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.ageMemory(ctx, *job); err != nil {
		t.Fatal(err)
	}
	got, err := e.DB.Agent().MemoryEvents(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	byContent := map[string]agent.MemoryEvent{}
	for _, l := range got {
		byContent[l.Content] = l
	}
	if l, ok := byContent["одинокое событие"]; !ok || l.Granularity != agent.GrainDay {
		t.Fatalf("single old event not regrained: %+v", got)
	}
	if l, ok := byContent["вчера"]; !ok || l.Granularity != agent.GrainEvent {
		t.Fatalf("recent event touched: %+v", got)
	}
	if _, ok := byContent["Отвечай кратко"]; !ok {
		t.Fatal("directive aged")
	}
	rolled := 0
	for _, l := range got {
		if l.Content == "итог периода" {
			rolled++
		}
	}
	// One day rollup (two events of the same day) and, unless both old lines
	// fall in different ISO weeks, one week rollup.
	if _, ok := byContent["утро"]; ok || m.rollups < 1 || rolled < 1 {
		t.Fatalf("day not rolled up: rollups=%d %+v", m.rollups, got)
	}
	if weekStart(day(60)) == weekStart(day(61)) {
		if _, ok := byContent["давно"]; ok {
			t.Fatalf("old week not rolled up: %+v", got)
		}
	}
	// Running again changes nothing.
	before := len(got)
	if err := e.ageMemory(ctx, *job); err != nil {
		t.Fatal(err)
	}
	if again, _ := e.DB.Agent().MemoryEvents(ctx, scope); len(again) != before {
		t.Fatalf("aging not stable: %d -> %d", before, len(again))
	}
}

func TestRetiredToolDenialNamesReplacement(t *testing.T) {
	e, _, _, scope := engineFixture(t)
	accept(t, e, scope, 1, "x", true)
	job := take(t, e, "respond")
	out, ran, err := e.execute(context.Background(), turn{job: *job}, "call:0:0", llm.ToolCall{ID: "c", Type: "function", Function: llm.ToolFunction{Name: "memory_save_summary", Arguments: `{}`}}, false, false, "")
	if err != nil || ran {
		t.Fatal(err)
	}
	var res struct {
		Content string `json:"content"`
	}
	if json.Unmarshal([]byte(out), &res) != nil || !strings.Contains(res.Content, "use memory_compaction") {
		t.Fatalf("denial %s", out)
	}
}
