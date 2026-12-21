//go:build !applecore && !tvcore

package core

import (
	"strings"
	"testing"
)

func TestFanqieRemoteLinks(t *testing.T) {
	const bookID = "7200000000000000001"
	// Remote page lists fanqie and parseOpen recognizes fanqienovel.com/page/<id>.
	if !strings.Contains(string(remoteHTML), `<option value="fanqie">番茄小说</option>`) ||
		!strings.Contains(string(remoteHTML), `['fanqie','番茄小说']`) {
		t.Fatal("remote.html missing fanqie cookie option or search chip")
	}
	if target, ok := parseOpen("https://fanqienovel.com/page/" + bookID); !ok || target.Source != ModeFanqie || target.ID != bookID {
		t.Fatalf("parseOpen fanqie page = %+v, %v", target, ok)
	}
}
