package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/queue"
)

// Long-term memory is a list of lines (see agent.MemoryEvent). Compaction only
// appends lines for new messages; it never rewrites the memory, so nothing it
// produces can push recent events out. Aging later merges old events into
// day and week lines, and the reply context is filled newest first.

const (
	toolMemoryAppend = "memory_append"
	toolMemoryRollup = "memory_rollup"
)

func memoryAppendTool(lineChars int) llm.Tool {
	params := fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{
"events":{"type":"array","maxItems":60,"description":"New events from ## New messages only, one item per distinct event, oldest first. Do not repeat anything already listed in ## Recent events. Use the date of the message the event comes from.","items":{"type":"object","additionalProperties":false,"properties":{
"date":{"type":"string","pattern":"^[0-9]{4}-[0-9]{2}-[0-9]{2}$","description":"YYYY-MM-DD of the message"},
"text":{"type":"string","maxLength":%d,"description":"What happened, as a past event (e.g. 'alert KubernetesJobFailed fired for backup job'), not a current state. Keep names, numbers and decisions."}},"required":["date","text"]}},
"directives":{"type":"array","maxItems":20,"description":"New explicit instructions from users about how you should behave, in imperative form ('Reply only in Russian'). Not descriptions of users.","items":{"type":"string","maxLength":%d}},
"notes":{"type":"array","maxItems":20,"description":"New stable facts worth remembering beyond a single event (who is who, what runs where). Not events.","items":{"type":"string","maxLength":%d}},
"remove":{"type":"array","maxItems":20,"description":"IDs of directives or notes from ## Current memory that the new messages make obsolete or that a new directive or note replaces.","items":{"type":"integer"}}},
"required":["events"]}`, lineChars, lineChars, lineChars)
	return llm.Tool{Type: "function", Function: llm.ToolFunction{Name: toolMemoryAppend,
		Description: "Add what the new messages contribute to this chat's long-term memory and end the turn. Existing memory is kept as is; only add new lines (and remove obsolete directives or notes).",
		Parameters:  json.RawMessage(params)}}
}

func memoryRollupTool(lineChars int) llm.Tool {
	params := fmt.Sprintf(`{"type":"object","additionalProperties":false,"properties":{
"text":{"type":"string","maxLength":%d,"description":"One line that merges all the given memory lines: keep every decision, name and number that still matters, drop repetition."}},
"required":["text"]}`, lineChars)
	return llm.Tool{Type: "function", Function: llm.ToolFunction{Name: toolMemoryRollup,
		Description: "Save the merged memory line and end the turn.", Parameters: json.RawMessage(params)}}
}

type appendResult struct {
	Events []struct {
		Date string `json:"date"`
		Text string `json:"text"`
	} `json:"events"`
	Directives []string `json:"directives"`
	Notes      []string `json:"notes"`
	Remove     []int64  `json:"remove"`
}

// memoryLines converts the model's answer into storage lines. Dates outside
// the processed messages are clamped into their range: the model must not
// invent when something happened.
func memoryLines(r turnResult, lineChars int, minDate, maxDate string) ([]agent.MemoryEvent, []int64, error) {
	var args appendResult
	switch {
	case r.Name == toolMemoryAppend:
		if json.Unmarshal([]byte(r.Arguments), &args) != nil {
			return nil, nil, errors.New("model returned invalid memory arguments")
		}
	case strings.TrimSpace(r.Prose) != "":
		// A model that answered in prose still described the messages: keep
		// it as one event rather than losing the batch.
		args.Events = append(args.Events, struct {
			Date string `json:"date"`
			Text string `json:"text"`
		}{Date: maxDate, Text: r.Prose})
	default:
		return nil, nil, errors.New("model returned no memory")
	}
	var out []agent.MemoryEvent
	for _, e := range args.Events {
		text := clipRunes(e.Text, lineChars)
		if text == "" {
			continue
		}
		out = append(out, agent.MemoryEvent{Kind: agent.MemoryEventKind, Granularity: agent.GrainEvent, Date: clampDate(e.Date, minDate, maxDate), Content: text})
	}
	for _, d := range args.Directives {
		if text := clipRunes(d, lineChars); text != "" {
			out = append(out, agent.MemoryEvent{Kind: agent.MemoryDirective, Content: text})
		}
	}
	for _, n := range args.Notes {
		if text := clipRunes(n, lineChars); text != "" {
			out = append(out, agent.MemoryEvent{Kind: agent.MemoryNote, Content: text})
		}
	}
	return out, args.Remove, nil
}

func clampDate(date, minDate, maxDate string) string {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return maxDate
	}
	if date < minDate {
		return minDate
	}
	if date > maxDate {
		return maxDate
	}
	return date
}

func clipRunes(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); limit > 0 && len(r) > limit {
		s = strings.TrimSpace(string(r[:limit-1])) + "…"
	}
	return s
}

// renderMemoryLine formats one line for a prompt.
func renderMemoryLine(e agent.MemoryEvent, withID bool) string {
	prefix := ""
	if withID {
		prefix = fmt.Sprintf("[#%d] ", e.ID)
	}
	switch e.Kind {
	case agent.MemoryEventKind:
		switch e.Granularity {
		case agent.GrainDay:
			return fmt.Sprintf("%s%s (day): %s", prefix, e.Date, e.Content)
		case agent.GrainWeek:
			return fmt.Sprintf("%s%s (week of): %s", prefix, e.Date, e.Content)
		}
		return fmt.Sprintf("%s%s: %s", prefix, e.Date, e.Content)
	}
	return "- " + prefix + e.Content
}

// renderMemory renders long-term memory within budget bytes: all directives
// and notes, then as many events as fit, chosen newest first and listed in
// chronological order. Older events are what overflow drops.
func renderMemory(lines []agent.MemoryEvent, budget int, withIDs bool) string {
	var directives, notes, events []string
	size := 0
	add := func(dst *[]string, line string) bool {
		if size+len(line)+1 > budget {
			return false
		}
		*dst = append(*dst, line)
		size += len(line) + 1
		return true
	}
	for _, e := range lines {
		switch e.Kind {
		case agent.MemoryDirective:
			add(&directives, renderMemoryLine(e, withIDs))
		case agent.MemoryNote:
			add(&notes, renderMemoryLine(e, withIDs))
		}
	}
	var timeline []agent.MemoryEvent
	for _, e := range lines {
		if e.Kind == agent.MemoryEventKind {
			timeline = append(timeline, e)
		}
	}
	sortTimeline(timeline)
	omitted := 0
	for i := len(timeline) - 1; i >= 0; i-- {
		if !add(&events, renderMemoryLine(timeline[i], withIDs)) {
			omitted = i + 1
			break
		}
	}
	for l, r := 0, len(events)-1; l < r; l, r = l+1, r-1 {
		events[l], events[r] = events[r], events[l]
	}
	var b strings.Builder
	if len(directives) > 0 {
		b.WriteString("### Directives\n" + strings.Join(directives, "\n") + "\n")
	}
	if len(notes) > 0 {
		b.WriteString("### Notes\n" + strings.Join(notes, "\n") + "\n")
	}
	if len(events) > 0 || omitted > 0 {
		b.WriteString("### Timeline\n")
		if omitted > 0 {
			fmt.Fprintf(&b, "(%d older events not shown; use memory_search)\n", omitted)
		}
		b.WriteString(strings.Join(events, "\n") + "\n")
	}
	return b.String()
}

func sortTimeline(events []agent.MemoryEvent) {
	sort.SliceStable(events, func(i, j int) bool {
		if events[i].Date != events[j].Date {
			return events[i].Date < events[j].Date
		}
		return events[i].ThroughID < events[j].ThroughID
	})
}

// memoryContext renders memory for the reply context, including a legacy
// summary that has not been converted yet.
func memoryContext(c agent.Context, budget int) string {
	out := renderMemory(c.Memory, budget, false)
	if legacy := strings.TrimSpace(c.Summary.Content); legacy != "" {
		out += legacy + "\n"
	}
	for _, ep := range c.Episodes {
		out += ep.Content + "\n"
	}
	return out
}

// compactionMessage is a message line with its timestamp, so event dates come
// from the history rather than from the model's guess.
func compactionMessage(m agent.Message) string {
	return time.UnixMilli(m.SentAt).UTC().Format("2006-01-02 15:04") + " " + promptMessage(m)
}

// memoryInput builds the compaction prompt: current directives and notes with
// IDs, the most recent events (to avoid duplicates) and at most maxMessages
// new messages within budget bytes. It returns the prompt, the last message
// included and the UTC date range of the included messages.
func memoryInput(c agent.Context, maxMessages, recent, budget int) (text string, through int64, minDate, maxDate string, included int) {
	var b strings.Builder
	var standing, timeline []agent.MemoryEvent
	for _, e := range c.Memory {
		if e.Kind == agent.MemoryEventKind {
			timeline = append(timeline, e)
		} else {
			standing = append(standing, e)
		}
	}
	b.WriteString("## Current memory\n")
	b.WriteString(renderMemory(standing, budget/4, true))
	sortTimeline(timeline)
	if len(timeline) > recent {
		timeline = timeline[len(timeline)-recent:]
	}
	b.WriteString("\n## Recent events\n")
	b.WriteString(renderMemory(timeline, budget/4, false))
	if len(c.ExplicitMemories) > 0 {
		// Users' own saved facts live apart (memory_save); listing them keeps
		// compaction from copying them into notes.
		b.WriteString("\n## Facts users saved themselves (already remembered; do not add them as notes)\n")
		b.WriteString(explicitMemoryContext(c.ExplicitMemories, budget/8))
	}
	b.WriteString("\n## Reactions to your messages\n" + reactionContext(c.Reactions, 12000) + "## New messages\n")
	for _, m := range c.Messages {
		if included >= maxMessages {
			break
		}
		line := compactionMessage(m)
		if b.Len()+len(line) > budget {
			break
		}
		b.WriteString(line)
		through, included = m.ID, included+1
		day := time.UnixMilli(m.SentAt).UTC().Format(time.DateOnly)
		if minDate == "" || day < minDate {
			minDate = day
		}
		if day > maxDate {
			maxDate = day
		}
	}
	return b.String(), through, minDate, maxDate, included
}

// compactMemory appends the memory lines for messages after the chat's
// checkpoint up to payloadThrough. A truncated answer is retried with half the
// messages, so one oversized batch never blocks compaction. It returns the
// run, the chat's compaction count and how many messages were absorbed.
func (e *Engine) compactMemory(ctx context.Context, job queue.Job, payloadThrough int64, phase string) (turnResult, int64, int, error) {
	revision, err := e.DB.Agent().MemoryRevision(ctx, job.Scope)
	if err != nil {
		return turnResult{}, 0, 0, err
	}
	history, err := e.DB.Agent().Context(ctx, job.Scope, payloadThrough, e.Config.Limit("compaction_messages"))
	if err != nil {
		return turnResult{}, 0, 0, err
	}
	if len(history.Messages) == 0 {
		return turnResult{}, 0, 0, nil
	}
	system, err := e.systemPrompt(ctx, job.Scope)
	if err != nil {
		return turnResult{}, 0, 0, err
	}
	corrections, err := e.correctionsContext(ctx, job.Scope, true)
	if err != nil {
		return turnResult{}, 0, 0, err
	}
	event := "\n## Event\n{\"type\":\"memory_compaction\"}\n" +
		"Add what ## New messages contribute to long-term memory. Write in the same language the chat participants use. " +
		"Each event is one line with the date of its message (the timestamp before each message). " +
		"Store explicit instructions from users as directives in imperative form.\n"
	lineChars := e.Config.Limit("memory_event_chars")
	maxMessages := len(history.Messages)
	noThinking := false
	for attempt := 0; ; attempt++ {
		text, through, minDate, maxDate, included := memoryInput(history, maxMessages, e.Config.Limit("memory_recent_events"), e.Config.Limit("compaction_input_bytes"))
		if through <= history.Summary.ThroughID || included == 0 {
			return turnResult{}, 0, 0, queue.WithPhase(errors.New("compaction input exceeds budget"), phase)
		}
		outcome, err := e.run(ctx, turn{job: job, messages: []llm.Message{{Role: "system", Content: system + e.runtimeContext(job.Scope.BotID)}, {Role: "user", Content: text + corrections + event}},
			terminal: []llm.Tool{memoryAppendTool(lineChars)}, compaction: true, budget: e.Config.Limit("compaction_output_tokens"), thinking: &noThinking})
		if truncated(err) && included > 1 && attempt < 2 {
			e.log().WarnContext(ctx, "memory compaction truncated; retrying with fewer messages", "job_id", job.ID, "messages", included, "next", included/2)
			maxMessages = included / 2
			continue
		}
		if err != nil {
			return outcome, 0, 0, queue.WithPhase(err, phase)
		}
		lines, remove, err := memoryLines(outcome, lineChars, minDate, maxDate)
		if err != nil {
			return outcome, 0, 0, queue.WithPhase(err, phase)
		}
		count, err := e.DB.Agent().AppendMemory(ctx, job, history.Summary.ThroughID, through, lines, remove, revision)
		if err != nil {
			return outcome, 0, 0, err
		}
		return outcome, count, included, nil
	}
}

// ageMemory merges old events into coarser lines: events older than
// memory_detail_days into one line per day, lines older than memory_day_days
// into one line per week. A group with a single line is relabelled without a
// model call. At most memory_rollups_per_job groups are summarised per run;
// the rest wait for the next compaction. Events past memory.retention are
// deleted.
func (e *Engine) ageMemory(ctx context.Context, job queue.Job) error {
	now := time.Now().UTC()
	if e.Config.MemoryRetention > 0 {
		cutoff := now.Add(-e.Config.MemoryRetention).Format(time.DateOnly)
		if _, err := e.DB.Agent().PruneMemory(ctx, job.Scope, cutoff); err != nil {
			return err
		}
	}
	lines, err := e.DB.Agent().MemoryEvents(ctx, job.Scope)
	if err != nil {
		return err
	}
	detailCutoff := now.AddDate(0, 0, -e.Config.Limit("memory_detail_days")).Format(time.DateOnly)
	dayCutoff := now.AddDate(0, 0, -e.Config.Limit("memory_day_days")).Format(time.DateOnly)
	type group struct {
		date, grain string
		lines       []agent.MemoryEvent
	}
	groups := map[string]*group{}
	var order []string
	for _, l := range lines {
		if l.Kind != agent.MemoryEventKind || l.Granularity == agent.GrainWeek && l.Date >= dayCutoff {
			continue
		}
		var key string
		var g group
		switch {
		case l.Date < dayCutoff:
			monday := weekStart(l.Date)
			key, g = "w"+monday, group{date: monday, grain: agent.GrainWeek}
		case l.Date < detailCutoff && l.Granularity == agent.GrainEvent:
			key, g = "d"+l.Date, group{date: l.Date, grain: agent.GrainDay}
		default:
			continue
		}
		if groups[key] == nil {
			groups[key] = &g
			order = append(order, key)
		}
		groups[key].lines = append(groups[key].lines, l)
	}
	sort.Strings(order) // "d…" before "w…" is irrelevant; dates order each kind oldest first.
	budget := e.Config.Limit("memory_rollups_per_job")
	lineChars := e.Config.Limit("memory_event_chars")
	for _, key := range order {
		g := groups[key]
		if len(g.lines) == 1 {
			if l := g.lines[0]; l.Granularity != g.grain || l.Date != g.date {
				if err := e.DB.Agent().RegrainMemory(ctx, job, l.ID, g.date, g.grain); err != nil {
					return err
				}
			}
			continue
		}
		if budget <= 0 {
			continue
		}
		budget--
		limit := lineChars * 2
		if g.grain == agent.GrainWeek {
			limit = lineChars * 3
		}
		text, err := e.rollup(ctx, job, g.grain, g.date, g.lines, limit)
		if err != nil {
			// A failed rollup leaves the lines as they are; the next run retries.
			e.log().WarnContext(ctx, "memory rollup failed", "job_id", job.ID, "grain", g.grain, "date", g.date, slog.String("error", err.Error()))
			continue
		}
		ids := make([]int64, len(g.lines))
		for i, l := range g.lines {
			ids[i] = l.ID
		}
		if err := e.DB.Agent().RollupMemory(ctx, job, ids, agent.MemoryEvent{Date: g.date, Granularity: g.grain, Content: text}); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) rollup(ctx context.Context, job queue.Job, grain, date string, lines []agent.MemoryEvent, limit int) (string, error) {
	var b strings.Builder
	period := "the day " + date
	if grain == agent.GrainWeek {
		period = "the week starting " + date
	}
	fmt.Fprintf(&b, "## Memory lines of %s\n", period)
	sortTimeline(lines)
	for _, l := range lines {
		b.WriteString(renderMemoryLine(l, false) + "\n")
	}
	b.WriteString("\n## Event\n{\"type\":\"memory_rollup\"}\nMerge these lines into one line for " + period + ". Write in the language of the lines.\n")
	system, err := e.systemPrompt(ctx, job.Scope)
	if err != nil {
		return "", err
	}
	noThinking := false
	outcome, err := e.run(ctx, turn{job: job, messages: []llm.Message{{Role: "system", Content: system}, {Role: "user", Content: b.String()}},
		terminal: []llm.Tool{memoryRollupTool(limit)}, compaction: true, budget: e.Config.Limit("compaction_output_tokens"), thinking: &noThinking})
	if err != nil {
		return "", err
	}
	text := ""
	if outcome.Name == toolMemoryRollup {
		var args struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(outcome.Arguments), &args) == nil {
			text = args.Text
		}
	} else {
		text = outcome.Prose
	}
	if text = clipRunes(text, limit); text == "" {
		return "", errors.New("model returned no rollup")
	}
	return text, nil
}

// weekStart returns the Monday of the ISO week containing date.
func weekStart(date string) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	offset := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -offset).Format(time.DateOnly)
}
