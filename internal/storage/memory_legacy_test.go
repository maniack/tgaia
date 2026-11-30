package storage

import (
	"testing"

	"github.com/maniack/tgaia/internal/agent"
)

func TestParseLegacyMemory(t *testing.T) {
	content := `## Указания
- Отвечай только по-русски.
## Факты
- Кластер mnc работает на k3s.
## Хронология
2026-11-04..2026-11-10: неделя миграции.
- подняли VictoriaLogs
- перенесли алерты
2026-11-20:
- алерт KubernetesJobFailed
- починили cronjob
2026-11-28: релиз 1.2, продолжение строки
которое перенеслось
- 2026-11-29 14:05: обсуждали трейсинг
`
	got := ParseLegacyMemory(content, "2026-11-01")
	want := []agent.MemoryEvent{
		{Kind: "directive", Content: "Отвечай только по-русски."},
		{Kind: "note", Content: "Кластер mnc работает на k3s."},
		{Kind: "event", Date: "2026-11-04", Granularity: "week", Content: "неделя миграции. подняли VictoriaLogs перенесли алерты"},
		{Kind: "event", Date: "2026-11-20", Granularity: "event", Content: "алерт KubernetesJobFailed"},
		{Kind: "event", Date: "2026-11-20", Granularity: "event", Content: "починили cronjob"},
		{Kind: "event", Date: "2026-11-28", Granularity: "event", Content: "релиз 1.2, продолжение строки которое перенеслось"},
		{Kind: "event", Date: "2026-11-29", Granularity: "event", Content: "обсуждали трейсинг"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d lines: %+v", len(got), got)
	}
	for i := range want {
		g := got[i]
		if g.Kind != want[i].Kind || g.Date != want[i].Date || (want[i].Granularity != "" && g.Granularity != want[i].Granularity) || g.Content != want[i].Content {
			t.Errorf("line %d = %+v, want %+v", i, g, want[i])
		}
	}
}

func TestParseLegacyMemoryWithoutSections(t *testing.T) {
	got := ParseLegacyMemory("Пользователь Игорь — оператор.\n2026-11-10: alert fired\nundated follow-up", "2026-11-01")
	if len(got) != 2 || got[0].Kind != "note" || got[1].Date != "2026-11-10" || got[1].Content != "alert fired undated follow-up" {
		t.Fatalf("%+v", got)
	}
	week := ParseLegacyMemory("## Хронология\n2026-11-04..2026-11-10:\n- a\n- b", "2026-11-01")
	if len(week) != 1 || week[0].Granularity != "week" || week[0].Content != "a b" {
		t.Fatalf("week heading: %+v", week)
	}
}
