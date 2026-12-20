//go:build coreheadless

package media

import (
	"context"
	"net/http"
)

func SetH5EDecryptNals(func([][]byte) ([][]byte, error)) {}

func H5EAvailable() bool { return false }

func cctvH5ESource(string) bool { return false }

func (route *proxyRoute) serveH5ESegment(ctx context.Context, w http.ResponseWriter, r *http.Request, target string) {
	http.Error(w, "h5e unavailable", http.StatusNotImplemented)
}
