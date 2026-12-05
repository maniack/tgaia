package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/agent"
	"github.com/maniack/tgaia/internal/chat"
	"github.com/maniack/tgaia/internal/config"
	"github.com/maniack/tgaia/internal/storage"
	"github.com/maniack/tgaia/internal/telegram"
)

type fakeBirthdates struct {
	answers map[int64]*telegram.Birthdate
	errs    map[int64]error
	calls   map[int64]int
}

func (f *fakeBirthdates) UserBirthdate(_ context.Context, userID int64) (*telegram.Birthdate, error) {
	if f.calls == nil {
		f.calls = map[int64]int{}
	}
	f.calls[userID]++
	if err := f.errs[userID]; err != nil {
		return nil, err
	}
	return f.answers[userID], nil
}

type rejection struct{}

func (rejection) Error() string  { return "rejected" }
func (rejection) Rejected() bool { return true }

func TestSyncBirthdatesIsBestEffort(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, config.Config{Database: config.Database{Driver: config.SQLite, DSN: config.NewSecret(filepath.Join(t.TempDir(), "birthdates.db"))}, ConnectTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Bots().Register(ctx, "test", 1, "CONFIG_BOT_ONE"); err != nil {
		t.Fatal(err)
	}
	store := db.Agent()
	// 7: visible birthdate; 8: hidden; 9: unknown to every bot; 10: bot account.
	for i, user := range []int64{7, 8, 9, 10} {
		in := agent.Incoming{Scope: chat.Scope{AgentID: "test", BotID: 1, ChatID: -100}, UpdateID: int64(i + 1), MessageID: int64(i + 1), UserID: user, Name: "u", ChatType: "group", Title: "Team", Text: "hi", SentAt: time.Now(), IsBot: user == 10}
		if err := store.Accept(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetBirthdate(ctx, "test", 8, 3, 4, 0); err != nil {
		t.Fatal(err)
	}
	first := &fakeBirthdates{errs: map[int64]error{7: rejection{}, 8: rejection{}, 9: rejection{}}}
	second := &fakeBirthdates{answers: map[int64]*telegram.Birthdate{7: {Day: 17, Month: 5, Year: 1990}}, errs: map[int64]error{9: rejection{}}}
	now := time.Now()
	syncBirthdates(ctx, store, "test", []birthdateSource{first, second}, now, nil)

	profile := func(id int64) agent.TelegramProfile {
		p, err := store.TelegramProfile(ctx, "test", id)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got := profile(7).Birthdate(); got != "1990-05-17" {
		t.Fatalf("birthdate from the second bot not stored: %q", got)
	}
	if got := profile(8).Birthdate(); got != "" {
		t.Fatalf("hidden birthdate not cleared: %q", got)
	}
	if got := profile(9).Birthdate(); got != "" {
		t.Fatalf("unreachable user got a birthdate: %q", got)
	}
	if first.calls[10]+second.calls[10] != 0 {
		t.Fatal("bot accounts must not be looked up")
	}

	// Everyone was checked: nothing is due again until the refresh period ends.
	syncBirthdates(ctx, store, "test", []birthdateSource{first, second}, now.Add(time.Hour), nil)
	if first.calls[7] != 1 {
		t.Fatalf("checked again too early: %d", first.calls[7])
	}

	// A transient failure keeps the stored value and retries sooner.
	flaky := &fakeBirthdates{errs: map[int64]error{7: errors.New("network error"), 8: errors.New("network error"), 9: errors.New("network error")}}
	later := now.Add(birthdateRefresh + time.Minute)
	syncBirthdates(ctx, store, "test", []birthdateSource{flaky}, later, nil)
	if got := profile(7).Birthdate(); got != "1990-05-17" {
		t.Fatalf("transient failure lost the birthdate: %q", got)
	}
	if len(flaky.calls) != 1 {
		t.Fatalf("batch should stop after a transient failure: %v", flaky.calls)
	}
	due, err := store.DueBirthdates(ctx, "test", later.Add(birthdateRetry-birthdateRefresh+time.Minute), 10)
	retryAt := later.Add(birthdateRetry - birthdateRefresh).UnixMilli()
	if err != nil || len(due) != 3 || due[2].UserID != 7 || due[2].CheckedAt != retryAt {
		t.Fatalf("deferred user not due for an early retry: %+v err=%v", due, err)
	}
}

func TestTelegramProfileBirthdate(t *testing.T) {
	if got := (agent.TelegramProfile{BirthDay: 1, BirthMonth: 2}).Birthdate(); got != "02-01" {
		t.Fatal(got)
	}
	if got := (agent.TelegramProfile{BirthDay: 1}).Birthdate(); got != "" {
		t.Fatal(got)
	}
}
