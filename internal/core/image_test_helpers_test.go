package core

import (
	"io"
	"net/http"
	"testing"
)

// coverBytes requests a cover route with the given Accept and reads the body.
func coverBytes(t *testing.T, c *Core, cover, accept string) (*http.Response, []byte) {
	t.Helper()
	req, _ := http.NewRequest("GET", cover, nil)
	req.Header.Set("Authorization", "Bearer "+c.Info().Token)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}
