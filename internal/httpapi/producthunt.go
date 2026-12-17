package httpapi

import (
	"net/http"
	"strings"

	"github.com/yilong-musk/feedmesh/internal/feed"
	"github.com/yilong-musk/feedmesh/internal/producthunt"
)

func (s *Server) handleProductHunt(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	kind, category := params.Get("feed"), params.Get("category")
	if section := strings.TrimSuffix(r.PathValue("section"), ".xml"); section != "" {
		if kind != "" || category != "" {
			kind = "invalid"
		} else if producthunt.IsCategory(section) {
			category = section
		} else {
			kind = section
		}
	}
	q, err := producthunt.Resolve(kind, category, s.cfg.Now())
	if err != nil {
		s.writeError(w, err)
		return
	}
	f, err := s.cfg.Service.GetProductHunt(r.Context(), q, limitParam(r, 20, 50), refreshParam(r))
	if r.URL.Path == "/api/v1/producthunt" {
		meta := map[string]any{"feed": q.Kind}
		if q.Category != "" {
			meta["category"] = q.Category
		}
		if q.Period != "" {
			meta["period"] = q.Period
		}
		s.serveJSON(w, "producthunt", f, err, meta)
		return
	}
	s.serveFeed(w, r, f, err, int(feed.ProductHuntTTL.Seconds()))
}
