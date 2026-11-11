package httpapi

import "net/http"

func (s *server) stats(w http.ResponseWriter, r *http.Request) {
	id := userFrom(r).ID
	s.writeStats(w, r, &id)
}

func (s *server) adminStats(w http.ResponseWriter, r *http.Request) {
	s.writeStats(w, r, nil)
}

func (s *server) writeStats(w http.ResponseWriter, r *http.Request, userID *int64) {
	stats, err := s.Store.StatsFor(r.Context(), userID)
	if err != nil {
		s.Logger.Printf("stats: %v", err)
		writeError(w, http.StatusInternalServerError, "Something went wrong.")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
