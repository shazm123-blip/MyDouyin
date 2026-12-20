package core

import "net/http"

// ServeEmbedded runs an in-process request through the same authenticated
// router as loopback HTTP. Media streams and WebSockets still use the server.
func (c *Core) ServeEmbedded(w http.ResponseWriter, r *http.Request) {
	if hp := c.apiHandler.Load(); hp != nil && *hp != nil {
		(*hp).ServeHTTP(w, r)
		return
	}
	http.Error(w, "core unavailable", http.StatusServiceUnavailable)
}
