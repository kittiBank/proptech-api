package integrations

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMockTracking(t *testing.T) {
	ctx := WithMockTracking(context.Background())
	assert.False(t, UsedMock(ctx))

	MarkMock(ctx)
	assert.True(t, UsedMock(ctx))
}

func TestMockTracking_childContextMarksParent(t *testing.T) {
	ctx := WithMockTracking(context.Background())
	child, cancel := context.WithCancel(ctx)
	defer cancel()

	MarkMock(child) // an adapter deep in the call stack gets a derived ctx
	assert.True(t, UsedMock(ctx))
}

func TestMockTracking_withoutTracker(t *testing.T) {
	ctx := context.Background()
	assert.NotPanics(t, func() { MarkMock(ctx) })
	assert.False(t, UsedMock(ctx))
}
