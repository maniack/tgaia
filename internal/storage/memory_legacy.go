package storage

import (
	"regexp"
	"strings"
	"time"

	"github.com/maniack/tgaia/internal/agent"
)

// Legacy summaries were one free-text document per chat. They are cut into
// memory lines by section and date:
//
//	## Указания / Directives / Instructions  -> directive
//	## Факты / Facts / Notes                 -> note
//	## Хронология / Timeline / History       -> event
//	YYYY-MM-DD: text                         -> event on that date
//	YYYY-MM-DD..YYYY-MM-DD: text             -> week rollup starting on the first date
//	- text under a dated heading             -> belongs to that date (or week)
//
// Undated lines in a timeline are appended to the preceding event; undated
// lines elsewhere become notes. fallbackDate dates timeline lines that come
// before any date.
var (
	legacyRange = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})\s*(?:\.\.|–|—)\s*(\d{4}-\d{2}-\d{2})\s*[:—–-]?\s*(.*)$`)
	legacyDate  = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})(?:\s+\d{1,2}:\d{2})?\s*[:—–-]?\s*(.*)$`)
)

type legacySection int

const (
	sectionUnknown legacySection = iota
	sectionDirectives
	sectionNotes
	sectionTimeline
)

func legacySectionOf(heading string) legacySection {
	h := strings.ToLower(heading)
	switch {
	case strings.Contains(h, "указан") || strings.Contains(h, "директив") || strings.Contains(h, "правил") ||
		strings.Contains(h, "directive") || strings.Contains(h, "instruction") || strings.Contains(h, "rule"):
		return sectionDirectives
	case strings.Contains(h, "факт") || strings.Contains(h, "заметк") || strings.Contains(h, "fact") || strings.Contains(h, "note"):
		return sectionNotes
	case strings.Contains(h, "хронолог") || strings.Contains(h, "событ") || strings.Contains(h, "истори") ||
		strings.Contains(h, "timeline") || strings.Contains(h, "chronolog") || strings.Contains(h, "event") || strings.Contains(h, "history"):
		return sectionTimeline
	}
	return sectionUnknown
}

// ParseLegacyMemory cuts a legacy summary into memory lines.
func ParseLegacyMemory(content, fallbackDate string) []agent.MemoryEvent {
	var out []agent.MemoryEvent
	section := sectionUnknown
	date, grain := "", agent.GrainEvent
	// heading is a dated line whose own text was empty: the bullets under it
	// are the events of that date.
	headingOnly := false
	appendTo := func(text string) bool {
		if len(out) == 0 || out[len(out)-1].Kind != agent.MemoryEventKind {
			return false
		}
		last := &out[len(out)-1]
		last.Content = strings.TrimSpace(last.Content + " " + text)
		return true
	}
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			section = legacySectionOf(strings.TrimLeft(line, "# "))
			date, grain, headingOnly = "", agent.GrainEvent, false
			continue
		}
		bullet := false
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "• ") {
			bullet = true
			line = strings.TrimSpace(line[strings.Index(line, " ")+1:])
		}
		if m := legacyRange.FindStringSubmatch(line); m != nil && validDate(m[1]) {
			date, grain = m[1], agent.GrainWeek
			text := strings.TrimSpace(m[3])
			headingOnly = text == ""
			if text != "" {
				out = append(out, agent.MemoryEvent{Kind: agent.MemoryEventKind, Date: date, Granularity: grain, Content: text})
			}
			continue
		}
		if m := legacyDate.FindStringSubmatch(line); m != nil && validDate(m[1]) {
			date, grain = m[1], agent.GrainEvent
			text := strings.TrimSpace(m[2])
			headingOnly = text == ""
			if text != "" {
				out = append(out, agent.MemoryEvent{Kind: agent.MemoryEventKind, Date: date, Granularity: grain, Content: text})
			}
			continue
		}
		switch {
		case section == sectionDirectives:
			out = append(out, agent.MemoryEvent{Kind: agent.MemoryDirective, Content: line})
		case section == sectionNotes:
			out = append(out, agent.MemoryEvent{Kind: agent.MemoryNote, Content: line})
		case date != "" && (bullet || headingOnly):
			// A bullet under a dated heading: its own event (or a line of the week).
			if grain == agent.GrainWeek && !headingOnly && appendTo(line) {
				continue
			}
			if grain == agent.GrainWeek && headingOnly && len(out) > 0 && out[len(out)-1].Date == date && out[len(out)-1].Granularity == agent.GrainWeek {
				appendTo(line)
				continue
			}
			out = append(out, agent.MemoryEvent{Kind: agent.MemoryEventKind, Date: date, Granularity: grain, Content: line})
		case section == sectionTimeline || date != "":
			if !appendTo(line) {
				d := date
				if d == "" {
					d = fallbackDate
				}
				out = append(out, agent.MemoryEvent{Kind: agent.MemoryEventKind, Date: d, Granularity: agent.GrainEvent, Content: line})
			}
		default:
			out = append(out, agent.MemoryEvent{Kind: agent.MemoryNote, Content: line})
		}
	}
	return out
}

func validDate(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}
