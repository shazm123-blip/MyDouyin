package core

import (
	"context"
	"encoding/json"
	"net/http"
)

// Each nonempty batch appends to the section. A final, empty section carries
// diagnostics; the caller never needs to re-request the sites that were slow.
type progressiveSearcher interface {
	searchProgress(context.Context, string, func([]MediaCard)) (SearchSection, error)
}

func streamSearch(a progressiveSearcher, mode Mode, label, query string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), searchTimeout)
		defer cancel()
		if r.URL.Query().Get("cache") == "refresh" {
			ctx = context.WithValue(ctx, forceCatalogKey{}, true)
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.Header().Set("Cache-Control", "no-store")
		encoder := json.NewEncoder(w)
		flush := http.NewResponseController(w)
		send := func(section SearchSection) {
			if r.Context().Err() != nil {
				return
			}
			section.Source, section.Label = mode, label
			if section.Items == nil {
				section.Items = []MediaCard{}
			}
			if err := encoder.Encode(struct {
				Sections []SearchSection `json:"sections"`
			}{[]SearchSection{section}}); err != nil {
				cancel()
				return
			}
			if err := flush.Flush(); err != nil {
				cancel()
			}
		}
		last, err := a.searchProgress(ctx, query, func(cards []MediaCard) { send(SearchSection{Items: cards}) })
		if err != nil {
			last.Error, last.ErrorCode = err.Error(), asError(err).Code
		}
		send(last)
	}
}
