package yt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestFillOwnersDeduplicatesAndTrimClears(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"contents": map[string]any{
				"singleColumnWatchNextResults": map[string]any{
					"results": map[string]any{
						"results": map[string]any{
							"contents": []any{
								map[string]any{
									"itemSectionRenderer": map[string]any{
										"contents": []any{
											map[string]any{
												"videoMetadataRenderer": map[string]any{
													"owner": map[string]any{
														"videoOwnerRenderer": map[string]any{
															"thumbnail": map[string]any{
																"thumbnails": []any{
																	map[string]any{"url": "https://yt3.ggpht.com/avatar.jpg", "width": 88},
																},
															},
															"navigationEndpoint": map[string]any{
																"browseEndpoint": map[string]any{
																	"browseId": "UC1234567890",
																},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		})
	}))
	defer srv.Close()

	c := New(Config{BaseURL: srv.URL, HTTPClient: srv.Client()})
	c.mu.Lock()
	c.session.OAuth = &oauthToken{AccessToken: "tok", RefreshToken: "ref", ExpiresAt: time.Now().Add(time.Hour)}
	c.mu.Unlock()

	items := []Video{
		{ID: "v1", Author: "SameChannel"},
		{ID: "v2", Author: "SameChannel"},
		{ID: "v3", Author: "SameChannel"},
	}
	c.FillOwners(context.Background(), items)

	if got := calls.Load(); got != 1 {
		t.Fatalf("FillOwners made %d requests for 3 videos by same author, want 1", got)
	}
	for i, it := range items {
		if it.AuthorAvatar != "https://yt3.ggpht.com/avatar.jpg" || it.ChannelID != "UC1234567890" {
			t.Fatalf("item[%d] owner not populated: %+v", i, it)
		}
	}

	c.Trim()
	c.mu.RLock()
	n := len(c.owners)
	c.mu.RUnlock()
	if n != 0 {
		t.Fatalf("owners count after Trim() = %d, want 0", n)
	}
}
