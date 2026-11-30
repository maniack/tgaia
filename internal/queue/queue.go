// Package queue defines durable jobs and their processing contracts without ORM types.
package queue

import (
	"context"
	"errors"
	"github.com/maniack/tgaia/internal/chat"
	"time"
)

var ErrLeaseLost = errors.New("queue lease lost")

type Scope = chat.Scope
type Input struct {
	Scope        Scope
	SenderChatID int64
	ActorUserID  int64  // Originating user; zero only for trusted system work.
	Key          string // Stable event/occurrence key, unique within scope; never a random retry ID.
	Kind         string
	Payload      []byte
	MaxAttempts  int
	AvailableAt  int64 // Unix milliseconds; zero means now.
	// Priority controls per-scope dispatch order. Lower values are served first.
	// 0 = human/system (default); 1 = background tasks. A higher-priority job
	// can be claimed even if lower-priority jobs in the same scope are pending
	// or leased, allowing human messages to bypass a running task backlog.
	Priority int
}
type Receipt struct {
	ID    int64
	Token string
}
type Job struct {
	Receipt
	Scope        Scope
	SenderChatID int64
	ActorUserID  int64
	Kind         string
	Payload      []byte
	Attempt      int
	MaxAttempts  int // Zero when the store predates attempt reporting.
}

// Exhausted reports whether this attempt was the job's last one.
func (j Job) Exhausted() bool { return j.MaxAttempts > 0 && j.Attempt >= j.MaxAttempts }

type Store interface {
	Claim(context.Context, []string, time.Duration) (*Job, error)
	Extend(context.Context, Receipt, time.Duration) error
	Complete(context.Context, Receipt) error
	Retry(context.Context, Receipt, time.Duration, string) error
	// Fail retires the job immediately without consuming the remaining attempts.
	Fail(context.Context, Receipt, string) error
}

type Handler func(context.Context, Job) error

type jobKey struct{}

// WithJob attaches the running job to ctx so that nested calls (LLM, MCP) can
// label their logs, metrics and spans without threading the job through every
// signature.
func WithJob(ctx context.Context, j Job) context.Context {
	return context.WithValue(ctx, jobKey{}, j)
}

// JobFrom returns the job attached by WithJob.
func JobFrom(ctx context.Context) (Job, bool) {
	j, ok := ctx.Value(jobKey{}).(Job)
	return j, ok
}
