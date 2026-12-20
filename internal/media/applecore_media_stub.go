//go:build applecore

package media

import (
	"context"
	"errors"
	"net/http"
	"time"
)

// ErrNeedsExternalPlayer is returned for a stream the built-in player cannot
// decode (e.g. unsupported codec or container).
var ErrNeedsExternalPlayer = errors.New("media: needs an external player")

// AudioTrack describes a playable audio track discovered inside an MKV stream.
type AudioTrack struct {
	TrackNum uint64
	Codec    string
	Language string
	Name     string
	Channels int
	Default  bool
	Label    string
}

// SubtitleTrack describes a container-embedded text subtitle track inside an MKV stream.
type SubtitleTrack struct {
	TrackNum uint64
	Codec    string
	Language string
	Name     string
	Default  bool
	Forced   bool
	Label    string
}

// SubtitleCue is a timed subtitle line extracted from a container track.
type SubtitleCue struct {
	Start time.Duration
	End   time.Duration
	Text  string
}

const mkvProbeTimeout = 10 * time.Second

type mkvPlan struct{}

func isMKVHeader([]byte) bool { return false }

func newMKVPlanWithAudio(context.Context, context.Context, *http.Client, string, map[string]string, []byte, int64, uint64) (*mkvPlan, error) {
	return nil, errors.New("mkv remux unsupported in applecore")
}

func (p *mkvPlan) trackInfo() ([]AudioTrack, uint64, []SubtitleTrack) { return nil, 0, nil }

func (p *mkvPlan) subtitleAt(uint64, time.Duration) string { return "" }

func (p *mkvPlan) subtitleCues(uint64) []SubtitleCue { return nil }

func (p *mkvPlan) serve(_ context.Context, w http.ResponseWriter, _ *http.Request, _ string) {
	http.Error(w, "mkv unavailable", http.StatusNotImplemented)
}

func (p *mkvPlan) trimCache() {}

func filterM3U8Ads(body string) (string, int) { return body, 0 }
