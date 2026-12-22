package httpapi

import (
	"net/http"
	"strings"
	"unicode"

	"github.com/yilong-musk/feedmesh/internal/apperr"
	"github.com/yilong-musk/feedmesh/internal/artificialanalysis"
)

func (s *Server) handleArtificialAnalysis(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	board := strings.TrimSuffix(r.PathValue("board"), ".xml")
	jsonView := r.URL.Path == "/api/v1/artificialanalysis"
	if jsonView {
		board = q.Get("board")
		if board == "" {
			board = "intelligence"
		}
	}
	creator := strings.TrimSpace(q.Get("creator"))
	open := q.Get("open_weights")
	if source, ok := artificialanalysis.Boards[board]; !ok || (!jsonView && q.Has("board")) || len(q["board"]) > 1 || len(q["creator"]) > 1 || len(q["open_weights"]) > 1 || (q.Has("open_weights") && (source != "language" || (open != "true" && open != "false"))) || len(creator) > 100 || strings.IndexFunc(q.Get("creator"), unicode.IsControl) >= 0 {
		s.writeError(w, apperr.New(apperr.CodeBadRequest, 0, "invalid artificial analysis board or filter"))
		return
	}
	f, err := s.cfg.Service.GetArtificialAnalysis(r.Context(), board, creator, limitParam(r, 20, 100), refreshParam(r), open == "true")
	if jsonView {
		meta := map[string]any{"board": board}
		if open == "true" {
			meta["open_weights"] = true
		}
		if creator != "" {
			meta["creator"] = creator
		}
		s.serveJSON(w, "artificialanalysis", f, err, meta)
		return
	}
	s.serveFeed(w, r, f, err, s.cfg.Service.ArtificialAnalysisMaxAge(f))
}
