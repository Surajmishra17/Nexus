package auth

import "context"

type contextKey int

const clientKey contextKey = iota

// WithClient attaches authenticated client information
// to the request context.
func WithClient(
	ctx context.Context,
	client Client,
) context.Context {

	return context.WithValue(
		ctx,
		clientKey,
		client,
	)
}

// ClientFromContext retrieves authenticated client information.
func ClientFromContext(
	ctx context.Context,
) (Client, bool) {

	client, ok := ctx.Value(clientKey).(Client)

	return client, ok
}
