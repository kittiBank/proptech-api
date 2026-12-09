package devoutbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestNew_validates(t *testing.T) {
	_, err := New(nil, 0, time.Hour, nil)
	assert.Error(t, err, "max must be > 0")
	_, err = New(nil, 10, 0, nil)
	assert.Error(t, err, "ttl must be > 0")
}

func TestChannel_Valid(t *testing.T) {
	assert.True(t, SMS.Valid())
	assert.True(t, LINE.Valid())
	assert.False(t, Channel("email").Valid())
}
