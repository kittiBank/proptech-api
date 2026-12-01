// Package integrations holds third-party adapters (port + mock + live per provider) and what they share.
package integrations

import (
	"context"
	"sync/atomic"
)

type mockKey struct{}

// WithMockTracking returns a ctx that records whether any mock adapter was used.
// The HTTP middleware installs it per request; httpx reads it to set meta.mock.
func WithMockTracking(ctx context.Context) context.Context {
	return context.WithValue(ctx, mockKey{}, new(atomic.Bool))
}

// MarkMock records that a mock adapter served part of this request. Mock adapters call it on every call.
// It is a no-op when ctx has no tracker (e.g. tests or the worker).
func MarkMock(ctx context.Context) {
	if f, ok := ctx.Value(mockKey{}).(*atomic.Bool); ok {
		f.Store(true)
	}
}

// UsedMock reports whether MarkMock was called on ctx (or a ctx derived from it).
func UsedMock(ctx context.Context) bool {
	f, ok := ctx.Value(mockKey{}).(*atomic.Bool)
	return ok && f.Load()
}
