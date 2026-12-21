//go:build applecore

package core

import "net/http"

func seedDefaultTVBoxSubscription(string) {}

func (c *Core) remoteRoutes() http.Handler { return http.NotFoundHandler() }

func serveDongpianIcon(http.ResponseWriter) bool { return false }
