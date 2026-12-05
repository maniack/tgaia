package storage

import (
	"context"
	"errors"
	"time"

	"github.com/maniack/tgaia/internal/agent"
)

// BirthdateDue is a known person whose birthdate should be (re)checked.
// CheckedAt is the claim token for ClaimBirthdate.
type BirthdateDue struct {
	UserID    int64
	CheckedAt int64
}

// DueBirthdates lists people (not bots) whose birthdate was last checked
// before the cutoff, never-checked first.
func (a *AgentStore) DueBirthdates(ctx context.Context, agentID string, before time.Time, limit int) ([]BirthdateDue, error) {
	var rows []BirthdateDue
	err := a.db.WithContext(ctx).Raw("SELECT user_id,birthdate_checked_at AS checked_at FROM seen_users WHERE agent_id=? AND is_bot=FALSE AND user_id>0 AND birthdate_checked_at<? ORDER BY birthdate_checked_at,user_id LIMIT ?", agentID, before.UnixMilli(), limit).Scan(&rows).Error
	if err != nil {
		return nil, errors.New("loading due birthdates failed")
	}
	return rows, nil
}

// ClaimBirthdate marks a check as started so concurrent workers skip the
// person. It reports false when another worker claimed it first.
func (a *AgentStore) ClaimBirthdate(ctx context.Context, agentID string, due BirthdateDue, now time.Time) (bool, error) {
	result := a.db.WithContext(ctx).Exec("UPDATE seen_users SET birthdate_checked_at=? WHERE agent_id=? AND user_id=? AND birthdate_checked_at=?", now.UnixMilli(), agentID, due.UserID, due.CheckedAt)
	if result.Error != nil {
		return false, errors.New("claiming birthdate check failed")
	}
	return result.RowsAffected == 1, nil
}

// SetBirthdate stores what Telegram answered; zero day and month clear a
// birthdate the person removed or hid.
func (a *AgentStore) SetBirthdate(ctx context.Context, agentID string, userID int64, day, month, year int) error {
	if day < 0 || day > 31 || month < 0 || month > 12 || year < 0 || (day == 0) != (month == 0) {
		return errors.New("invalid birthdate")
	}
	if err := a.db.WithContext(ctx).Exec("UPDATE seen_users SET birth_day=?,birth_month=?,birth_year=? WHERE agent_id=? AND user_id=?", day, month, year, agentID, userID).Error; err != nil {
		return errors.New("saving birthdate failed")
	}
	return nil
}

// RetryBirthdateAt moves the next check of a claimed person to an earlier
// time, after a transient failure.
func (a *AgentStore) RetryBirthdateAt(ctx context.Context, agentID string, userID int64, checkedAt time.Time) error {
	if err := a.db.WithContext(ctx).Exec("UPDATE seen_users SET birthdate_checked_at=? WHERE agent_id=? AND user_id=?", checkedAt.UnixMilli(), agentID, userID).Error; err != nil {
		return errors.New("rescheduling birthdate check failed")
	}
	return nil
}

// KnownBirthdates returns the profiles of the given people that have a known
// birthdate; the caller decides which of them fall on a given day.
func (a *AgentStore) KnownBirthdates(ctx context.Context, agentID string, userIDs []int64) ([]agent.TelegramProfile, error) {
	profiles := make([]agent.TelegramProfile, 0)
	if len(userIDs) == 0 {
		return profiles, nil
	}
	err := a.db.WithContext(ctx).Table("seen_users").Where("agent_id=? AND user_id IN ? AND is_bot=FALSE AND birth_day>0 AND birth_month>0", agentID, userIDs).Order("user_id").Find(&profiles).Error
	if err != nil {
		return nil, errors.New("loading birthdates failed")
	}
	return profiles, nil
}
