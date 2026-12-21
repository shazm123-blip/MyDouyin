//go:build applecore

package media

import (
	"errors"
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

var openMKV mkvProbe // No Matroska parser in the Apple build.

func filterM3U8Ads(body string) (string, int) { return body, 0 }
