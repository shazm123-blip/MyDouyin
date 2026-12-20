package tvbox

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCatalogSearchBudgets(t *testing.T) {
	for _, tc := range []struct {
		name             string
		matches, timeout int
		trim             bool
	}{
		{"enough", 6, 0, true}, {"rare", 1, 0, false}, {"configured", 6, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/slow" {
					select {
					case <-r.Context().Done():
						return
					case <-time.After(250 * time.Millisecond):
					}
				}
				io.WriteString(w, `{"list":[`)
				for i := range tc.matches {
					if i > 0 {
						io.WriteString(w, ",")
					}
					fmt.Fprintf(w, `{"vod_id":"%d","vod_name":"row","vod_pic":"p"}`, i+1)
				}
				io.WriteString(w, `]}`)
			}))
			defer srv.Close()
			sites := []Site{{Key: "slow", Type: SiteT4, API: srv.URL + "/slow", Searchable: 1, Timeout: tc.timeout},
				{Key: "ok1", Type: SiteT4, API: srv.URL + "/ok", Searchable: 1}, {Key: "ok2", Type: SiteT4, API: srv.URL + "/ok", Searchable: 1}}
			calls := 0
			hits := newTestClient().searchSites(t.Context(), sites, "q", func(SearchHit) { calls++ }, 25*time.Millisecond)
			if calls != 3 || len(hits) != 3 || hits[0].SiteKey != "slow" || (hits[0].Err != "") != tc.trim || len(hits[1].Items) != tc.matches || len(hits[2].Items) != tc.matches {
				t.Fatal(calls, hits)
			}
		})
	}
}
