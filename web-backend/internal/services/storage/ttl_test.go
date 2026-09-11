package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestPresignedTTLsUseHTMLDefaults(t *testing.T) {
	t.Setenv("PRESIGNED_GET_TTL", "")
	t.Setenv("PRESIGNED_PUT_TTL", "")

	assert.Equal(t, 30*time.Minute, PresignedGetTTL())
	assert.Equal(t, 10*time.Minute, PresignedPutTTL())
}
