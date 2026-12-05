package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/agent"
)

func TestBirthdayOnAndAge(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 0, 0, 0, time.UTC) }
	p := agent.TelegramProfile{BirthDay: 17, BirthMonth: 5, BirthYear: 1990}
	if !p.BirthdayOn(day(2026, 5, 17)) || p.BirthdayOn(day(2026, 5, 18)) || p.AgeOn(day(2026, 5, 17)) != 36 || p.AgeOn(day(2026, 5, 16)) != 35 {
		t.Fatal("plain birthday mismatched")
	}
	leap := agent.TelegramProfile{BirthDay: 29, BirthMonth: 2, BirthYear: 2000}
	if !leap.BirthdayOn(day(2026, 2, 28)) || leap.BirthdayOn(day(2028, 2, 28)) || !leap.BirthdayOn(day(2028, 2, 29)) || leap.AgeOn(day(2026, 2, 28)) != 26 {
		t.Fatal("29 February is not celebrated on 28 February in non-leap years")
	}
	if (agent.TelegramProfile{BirthDay: 17, BirthMonth: 5}).AgeOn(day(2026, 5, 17)) != 0 {
		t.Fatal("age without a year")
	}
}

func TestPromptMentionsBirthdaysToday(t *testing.T) {
	e, model, _, scope := engineFixture(t)
	ctx := context.Background()
	now := time.Date(2026, 5, 17, 9, 0, 0, 0, time.UTC)
	e.Now = func() time.Time { return now }
	acceptFrom(t, e, scope, 1, 7, "Иван", "ivan", "привет")
	acceptFrom(t, e, scope, 2, 8, "Мария", "maria", "всем привет")
	store := e.DB.Agent()
	for _, b := range []struct{ user, day, month, year int64 }{{7, 17, 5, 1990}, {8, 18, 5, 0}} {
		if err := store.SetBirthdate(ctx, "a", b.user, int(b.day), int(b.month), int(b.year)); err != nil {
			t.Fatal(err)
		}
	}
	job := take(t, e, "respond")
	if err := e.Respond(ctx, *job); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Queue().Complete(ctx, job.Receipt); err != nil {
		t.Fatal(err)
	}
	var in string
	for _, m := range model.input {
		in += m.Content
	}
	if !strings.Contains(in, "## Birthdays today\nToday (2026-05-17, UTC) is the birthday of:\n- \"Иван\" @ivan id=7 (turns 36)\n") {
		t.Fatalf("birthday missing from prompt:\n%s", in)
	}
	if strings.Contains(in, "@maria id=8 (turns") || strings.Count(in, "## Birthdays today") != 1 {
		t.Fatal("wrong birthday listed")
	}
	if !strings.Contains(in, `"birthdate":"1990-05-17"`) {
		t.Fatal("sender profile lacks the birthdate")
	}

	now = now.Add(24 * time.Hour)
	model.input = nil
	acceptFrom(t, e, scope, 3, 8, "Мария", "maria", "ещё раз")
	for i := 0; i < 2; i++ {
		job = take(t, e, "respond")
		if err := e.Respond(ctx, *job); err != nil {
			t.Fatal(err)
		}
		if err := e.DB.Queue().Complete(ctx, job.Receipt); err != nil {
			t.Fatal(err)
		}
	}
	in = ""
	for _, m := range model.input {
		in += m.Content
	}
	if !strings.Contains(in, "- \"Мария\" @maria id=8\n") || strings.Contains(in, "@ivan id=7 (turns") {
		t.Fatalf("next day birthday wrong:\n%s", in)
	}
}
