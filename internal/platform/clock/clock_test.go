package clock

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestSystem_nowIsUTC(t *testing.T) {
	before := time.Now()
	now := System().Now()
	assert.Equal(t, time.UTC, now.Location())
	assert.WithinDuration(t, before, now, time.Second)
}

func TestFake(t *testing.T) {
	bkk := time.FixedZone("ICT", 7*60*60)
	start := time.Date(2026, 12, 2, 9, 0, 0, 0, bkk)
	c := NewFake(start)

	assert.Equal(t, start.UTC(), c.Now(), "fake time is UTC too")
	assert.Equal(t, time.UTC, c.Now().Location())
	assert.Equal(t, c.Now(), c.Now(), "time stands still until moved")

	c.Advance(24 * time.Hour)
	assert.Equal(t, start.Add(24*time.Hour).UTC(), c.Now())

	later := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	c.Set(later)
	assert.Equal(t, later, c.Now())
}

func TestFake_concurrentUse(t *testing.T) {
	c := NewFake(time.Unix(0, 0))
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			c.Advance(time.Second)
			_ = c.Now()
		})
	}
	wg.Wait()
	assert.Equal(t, time.Unix(10, 0).UTC(), c.Now())
}
