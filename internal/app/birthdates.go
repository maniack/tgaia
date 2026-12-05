package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/maniack/tgaia/internal/storage"
	"github.com/maniack/tgaia/internal/telegram"
)

const (
	birthdateTick    = time.Minute
	birthdateRefresh = 24 * time.Hour
	birthdateRetry   = time.Hour
	birthdateBatch   = 20
	birthdateTimeout = 10 * time.Second
)

// birthdateSource is one bot able to look a user up with getChat.
type birthdateSource interface {
	UserBirthdate(ctx context.Context, userID int64) (*telegram.Birthdate, error)
}

// refreshBirthdates keeps the birthdates of known people fresh for the
// profile. It is best effort: any failure just leaves the birthdate unknown.
func refreshBirthdates(ctx context.Context, r *runtime) {
	ticker := time.NewTicker(birthdateTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			current := r.current.Load()
			if current == nil || current.config.TelegramMode == "mock" {
				continue
			}
			sources := make([]birthdateSource, 0, len(current.config.Bots))
			for _, bot := range current.config.Bots {
				if client := clientForBot(current, bot.ID); client != nil {
					sources = append(sources, client)
				}
			}
			syncBirthdates(ctx, r.db.Agent(), current.config.AgentID, sources, time.Now(), r.log)
		}
	}
}

// syncBirthdates checks one batch of due people. Each person is asked through
// every bot until one gets an answer, since a bot can only look up users it
// has seen. Definite refusals (the bot cannot see the user) wait a full
// refresh period; transient failures retry sooner and end the batch.
func syncBirthdates(ctx context.Context, store *storage.AgentStore, agentID string, sources []birthdateSource, now time.Time, log *slog.Logger) {
	if len(sources) == 0 {
		return
	}
	due, err := store.DueBirthdates(ctx, agentID, now.Add(-birthdateRefresh), birthdateBatch)
	if err != nil {
		if log != nil && ctx.Err() == nil {
			log.Warn("birthdate refresh failed", slog.String("error", err.Error()))
		}
		return
	}
	for _, person := range due {
		if ctx.Err() != nil {
			return
		}
		if claimed, err := store.ClaimBirthdate(ctx, agentID, person, now); err != nil || !claimed {
			continue
		}
		birthdate, answered, transient := lookupBirthdate(ctx, sources, person.UserID)
		switch {
		case answered:
			day, month, year := 0, 0, 0
			if birthdate != nil {
				day, month, year = birthdate.Day, birthdate.Month, birthdate.Year
			}
			if err := store.SetBirthdate(ctx, agentID, person.UserID, day, month, year); err != nil && log != nil {
				log.Warn("saving birthdate failed", "user_id", person.UserID)
			}
		case transient:
			_ = store.RetryBirthdateAt(ctx, agentID, person.UserID, now.Add(birthdateRetry-birthdateRefresh))
			if log != nil {
				log.Debug("birthdate lookup deferred", "user_id", person.UserID)
			}
			return
		}
	}
}

func lookupBirthdate(ctx context.Context, sources []birthdateSource, userID int64) (birthdate *telegram.Birthdate, answered, transient bool) {
	for _, source := range sources {
		callCtx, cancel := context.WithTimeout(ctx, birthdateTimeout)
		birthdate, err := source.UserBirthdate(callCtx, userID)
		cancel()
		if err == nil {
			return birthdate, true, false
		}
		var rejected interface{ Rejected() bool }
		if !errors.As(err, &rejected) || !rejected.Rejected() {
			transient = true
		}
	}
	return nil, false, transient
}
