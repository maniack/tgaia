package service

import (
	"context"
	"errors"
	"testing"

	"github.com/maniack/tgaia/internal/llm"
	"github.com/maniack/tgaia/internal/queue"
)

// scriptModel calls a tool first, then answers with the scripted prose turns.
type scriptModel struct {
	toolFixture
	prose    []string
	fallback string
}

func (m *scriptModel) CompleteTools(ctx context.Context, in []llm.Message, _ []llm.Tool) (llm.Message, error) {
	if in[len(in)-1].Role == "user" {
		return m.toolFixture.CompleteTools(ctx, in, nil)
	}
	text := m.prose[0]
	m.prose = m.prose[1:]
	return llm.Message{Role: "assistant", Content: text}, nil
}
func (m *scriptModel) Complete(context.Context, []llm.Message) (string, error) {
	return m.fallback, nil
}

func TestBlankFallbackDeliversWrittenAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		prose          []string
		fallback, want string
	}{
		"forced turn preferred":           {[]string{"first", "second"}, "\n", "second"},
		"draft when forced turn is blank": {[]string{"first", " . "}, "", "first"},
		"proper completion wins":          {[]string{"first", "second"}, "proper", "proper"},
		"emoji is an answer":              {[]string{"first", "second"}, "👍", "👍"},
		"nothing to say":                  {[]string{"...", "-"}, " ", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, _, scope := engineFixture(t)
			m := &scriptModel{prose: c.prose, fallback: c.fallback}
			e.Tools, e.Model = &m.toolFixture, m
			accept(t, e, scope, 1, "lookup", true)
			job := take(t, e, "respond")
			result, err := runTools(context.Background(), e, *job, []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "lookup"}})
			if result.Prose != c.want {
				t.Fatalf("prose %q, want %q (err %v)", result.Prose, c.want, err)
			}
			if class, _ := queue.Classify(err); (c.want == "") != (class == "llm_invalid") {
				t.Fatalf("err %v", err)
			}
		})
	}
}

// loopingModel gets stuck in its reasoning for the first stuck requests.
type loopingModel struct {
	toolFixture
	stuck    int
	reasons  []string
	thinking []bool
}

func (m *loopingModel) CompleteTools(ctx context.Context, in []llm.Message, tools []llm.Tool) (llm.Message, error) {
	m.reasons = append(m.reasons, llm.Reason(ctx))
	_, set := llm.Thinking(ctx)
	m.thinking = append(m.thinking, set)
	if len(m.reasons) <= m.stuck {
		return llm.Message{}, llm.WithPartial(queue.Fail(llm.ClassTimeout, false, errors.New("loop")), llm.Partial{AbortCause: "reasoning", ReasoningBytes: 16001})
	}
	return llm.Message{Role: "assistant", Content: "answer"}, nil
}

func TestRunawayReasoningIsRetriedOnce(t *testing.T) {
	for _, stuck := range []int{1, 2} {
		e, _, _, scope := engineFixture(t)
		m := &loopingModel{stuck: stuck}
		e.Tools, e.Model = &m.toolFixture, m
		accept(t, e, scope, 1, "hi", true)
		job := take(t, e, "respond")
		result, err := runTools(context.Background(), e, *job, []llm.Message{{Role: "system", Content: "test"}, {Role: "user", Content: "hi"}})
		if len(m.reasons) != 2 || m.reasons[1] != "runaway_reasoning" || m.thinking[0] != m.thinking[1] {
			t.Fatalf("reasons %q thinking %v", m.reasons, m.thinking)
		}
		if stuck == 1 && (err != nil || result.Prose != "answer") {
			t.Fatalf("result %+v err %v", result, err)
		}
		if _, terminal := queue.Classify(err); stuck == 2 && (err == nil || terminal) {
			t.Fatalf("second loop must stay retryable: %v", err)
		}
	}
}
