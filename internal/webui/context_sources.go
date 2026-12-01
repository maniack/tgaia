package webui

import (
	"context"
	"net/http"
	"strconv"

	"github.com/maniack/tgaia/internal/config"
)

func (s *Server) workerConfig(ctx context.Context) (config.App, error) {
	if s.Settings == nil {
		return s.Config, nil
	}
	values, _, err := s.Settings.LoadResolved(ctx, "worker")
	if err != nil {
		return config.App{}, err
	}
	return s.Base.WithSettings(values)
}
func (s *Server) contextSources(w http.ResponseWriter, r *http.Request) {
	sc := scope(r)
	data, err := s.DB.Agent().Context(r.Context(), sc, 0, 50)
	if err != nil {
		result(w, err)
		return
	}
	corrections, err := s.DB.Agent().Corrections(r.Context(), sc, "approved")
	if err != nil {
		result(w, err)
		return
	}
	// This is a source inventory, not the exact prompt for a particular worker run.
	send(w, map[string]any{"knowledge": data.Knowledge, "memory": data.Memory, "facts": data.ExplicitMemories, "corrections": corrections, "messages": len(data.Messages)})
}
func (s *Server) sourceMessage(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("message_id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "Invalid message ID", 400)
		return
	}
	rows, err := s.DB.Agent().AdminSourceMessage(r.Context(), scope(r), id)
	if err != nil || len(rows) == 0 {
		http.Error(w, "Source message unavailable", 404)
		return
	}
	send(w, rows[0])
}
