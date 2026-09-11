package storage

import (
	"log"
	"os"
	"strings"
	"time"
)

const (
	DefaultPresignedGetTTL = 30 * time.Minute
	DefaultPresignedPutTTL = 10 * time.Minute
)

func durationFromEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		log.Printf("Ignoring invalid %s=%q, using %s", name, raw, fallback)
		return fallback
	}
	return value
}

func PresignedGetTTL() time.Duration {
	return durationFromEnv("PRESIGNED_GET_TTL", DefaultPresignedGetTTL)
}

func PresignedPutTTL() time.Duration {
	return durationFromEnv("PRESIGNED_PUT_TTL", DefaultPresignedPutTTL)
}

func ExpiresInSeconds(duration time.Duration) int {
	return int(duration.Round(time.Second) / time.Second)
}
