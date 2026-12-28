package middleware

import "net/http"

// Middleware represents an HTTP handler wrapper.
type Middleware func(http.Handler) http.Handler

// Chain combines multiple middleware functions.
func Chain(
	handler http.Handler,
	middlewares ...Middleware,
) http.Handler {

	for i := len(middlewares) - 1; i >= 0; i-- {

		handler = middlewares[i](handler)
	}

	return handler
}
