//go:build applecore && darwin

package core

import (
	"context"
	"testing"
)

func TestAppleJSCYouTubeNPlayer(t *testing.T) {
	p, err := compileYTNPlayer(context.Background(), "https://youtube.com/base.js", `(function() {
		return function(n) { return "solved:" + n.split("").reverse().join(""); };
	})()`)
	if err != nil {
		t.Fatalf("compileYTNPlayer: %v", err)
	}
	defer p.trim()

	got, err := p.call(context.Background(), "abc123")
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if got != "solved:321cba" {
		t.Fatalf("got %q, want solved:321cba", got)
	}
}
