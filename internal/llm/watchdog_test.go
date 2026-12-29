package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maniack/tgaia/internal/config"
	"github.com/maniack/tgaia/internal/queue"
)

func TestReasoningLimit(t *testing.T) {
	think := `{"choices":[{"delta":{"reasoning_content":"` + strings.Repeat("x", 50) + `"}}]}`
	serve := func(hang bool, chunks ...string) (*Client, chan struct{}) {
		gone := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !hang {
				sse(w, chunks...)
				return
			}
			for _, chunk := range chunks {
				_, _ = w.Write([]byte("data: " + chunk + "\n\n"))
			}
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				close(gone)
			case <-time.After(5 * time.Second):
			}
		}))
		t.Cleanup(server.Close)
		client, err := New(server.URL, "m", config.NewSecret(""))
		if err != nil {
			t.Fatal(err)
		}
		return client, gone
	}
	ask := func(c *Client, limit int) (string, error) {
		return c.Complete(WithReasoningLimit(context.Background(), limit), []Message{{Role: "user", Content: "x"}})
	}

	client, gone := serve(true, think, think, think)
	_, err := ask(client, 120)
	if class, terminal := queue.Classify(err); !RunawayReasoning(err) || class != ClassTimeout || terminal {
		t.Fatalf("runaway: %v class %q terminal %v", err, class, terminal)
	}
	select { // The provider must see the disconnect, or it keeps generating.
	case <-gone:
	case <-time.After(2 * time.Second):
		t.Fatal("stream was not closed")
	}

	answer := `{"choices":[{"delta":{"content":"ok"}}]}`
	for name, c := range map[string]struct {
		limit  int
		chunks []string
	}{
		"below the limit":      {1000, []string{think, think, think, answer}},
		"disabled":             {0, []string{think, think, think, answer}},
		"answer already began": {120, []string{think, answer, think, think}},
	} {
		client, _ := serve(false, c.chunks...)
		if text, err := ask(client, c.limit); err != nil || text != "ok" {
			t.Errorf("%s: %q %v", name, text, err)
		}
	}
}
