package server

import (
	"context"
	"strings"

	"mupibox/internal/store"
)

type remoteAppScopeContextKey struct{}

// WithRemoteAppScope marks an in-process request as originating from an
// already end-to-end-authenticated MuPiBox remote app session. It is not
// represented by an HTTP header, so network clients cannot forge it.
func WithRemoteAppScope(ctx context.Context, scope string) context.Context {
	return context.WithValue(ctx, remoteAppScopeContextKey{}, store.NormalizeAppPairingScope(scope))
}

func remoteAppScope(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	scope, ok := ctx.Value(remoteAppScopeContextKey{}).(string)
	scope = store.NormalizeAppPairingScope(strings.TrimSpace(scope))
	return scope, ok
}
