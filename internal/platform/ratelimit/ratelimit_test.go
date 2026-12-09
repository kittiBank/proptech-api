package ratelimit

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestRule_Validate(t *testing.T) {
	assert.NoError(t, Rule{Name: "x", Limit: 1, Window: time.Second}.Validate())
	assert.Error(t, Rule{Name: "", Limit: 1, Window: time.Second}.Validate())
	assert.Error(t, Rule{Name: "x", Limit: 0, Window: time.Second}.Validate())
	assert.Error(t, Rule{Name: "x", Limit: 1, Window: 0}.Validate())
}

func TestUnlimited(t *testing.T) {
	res, err := Unlimited{}.Allow(t.Context(), Rule{}, "k")
	assert.NoError(t, err)
	assert.True(t, res.Allowed)
}
