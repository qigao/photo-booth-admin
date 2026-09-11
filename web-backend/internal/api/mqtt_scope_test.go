package api

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	if err := os.Setenv("PICIMPACT_DOMAIN", "booth"); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}
