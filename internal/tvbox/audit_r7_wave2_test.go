package tvbox

import (
	"testing"
	"time"
)

func TestClientTrimClearsTransientRoutingAndTokenMaps(t *testing.T) {
	c := New(Config{})
	t.Cleanup(func() { _ = c.Close() })

	future := time.Now().Add(time.Hour)
	c.mu.Lock()
	c.parses = []ParseRule{{Name: "keep-parse", URL: "https://parse.example.com/?url="}}
	c.httpPreferred = map[string]time.Time{"legacy.example.com": future}
	c.proxyHosts = map[string]time.Time{"cdn.example.com": future}
	c.remoteTokens = map[string]remoteToken{"sub-1": {}}
	c.mu.Unlock()

	c.Trim()

	c.mu.RLock()
	httpLen := len(c.httpPreferred)
	proxyLen := len(c.proxyHosts)
	tokenLen := len(c.remoteTokens)
	parsesLen := len(c.parses)
	c.mu.RUnlock()

	if httpLen != 0 || proxyLen != 0 || tokenLen != 0 {
		t.Fatalf("Trim left transient entries: httpPreferred=%d proxyHosts=%d remoteTokens=%d",
			httpLen, proxyLen, tokenLen)
	}
	if parsesLen != 1 {
		t.Fatalf("Trim unexpectedly cleared active parse rules: len=%d", parsesLen)
	}

	var nilClient *Client
	nilClient.Trim()
}
