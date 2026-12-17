package core

import (
	"context"
	"net/http"
	"testing"
	"time"

	"douyin/internal/hub"
)

func TestPlayLocalResume(t *testing.T) {
	c := startCore(t, Config{})
	for _, tt := range []struct {
		name          string
		mode          Mode
		pos, duration int
		session       PlaySession
		want          int
	}{
		{"youtube", ModeYouTube, 43, 824, PlaySession{}, 43},
		{"barely started", ModeYouTube, 2, 824, PlaySession{}, 0},
		{"finished", ModeYouTube, 822, 824, PlaySession{}, 0},
		{"new duration", ModeYouTube, 43, 0, PlaySession{DurationSec: 42}, 0},
		{"live", ModeYouTube, 43, 824, PlaySession{IsLive: true}, 0},
		{"same part", ModeBili, 43, 824, PlaySession{Episodes: []Episode{{Ref: 123}}}, 43},
		{"different part", ModeBili, 43, 824, PlaySession{Episodes: []Episode{{Ref: 456}}}, 0},
		{"same part by index", ModeBili, 43, 824, PlaySession{CurrentEpisodeIndex: 1}, 43},
		{"different part by index", ModeBili, 43, 824, PlaySession{CurrentEpisodeIndex: 0}, 0},
		{"server wins", ModeBili, 43, 824, PlaySession{ResumePositionSec: 89}, 89},
		{"album handles resume", ModeXimalaya, 43, 824, PlaySession{}, 0},
		{"drama handles resume", ModeHongguo, 43, 824, PlaySession{}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id := tt.name
			item := hub.Item{
				Source: hubSource(tt.mode), ID: id,
				Progress: time.Duration(tt.pos) * time.Second, Duration: time.Duration(tt.duration) * time.Second,
			}
			if tt.mode == ModeBili {
				item.Episode = 2
				if len(tt.session.Episodes) > 0 {
					item.Ref = 123
				}
			}
			c.env.hub.Record(item)
			c.modes[tt.mode].a = &stubLiveAdapter{
				playFn: func(context.Context, *PlayScope, PlayRequest) (PlaySession, error) {
					return tt.session, nil
				},
			}
			var got PlaySession
			code := call(t, c, "POST", "/api/v1/play", PlayRequest{Source: tt.mode, ID: id}, &got)
			if code != http.StatusOK || got.ResumePositionSec != tt.want {
				t.Fatalf("play: %d, resume %d, want %d", code, got.ResumePositionSec, tt.want)
			}
		})
	}
}
