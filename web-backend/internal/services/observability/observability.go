package observability

import (
	"encoding/json"
	"log"
	"strings"
	"time"
)

// FormatEvent creates one structured JSON log line. Sensitive-looking fields
// are dropped at the logging boundary so callers cannot accidentally emit
// passwords, tokens, or credential material while adding diagnostics.
func FormatEvent(event string, fields map[string]any) (string, error) {
	record := make(map[string]any, len(fields)+2)
	record["at"] = time.Now().UTC().Format(time.RFC3339Nano)
	record["event"] = strings.TrimSpace(event)
	for key, value := range fields {
		if sensitiveKey(key) {
			continue
		}
		record[key] = value
	}
	data, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func LogEvent(event string, fields map[string]any) {
	line, err := FormatEvent(event, fields)
	if err != nil {
		log.Printf(`{"event":"log.serialization_failed","reason":%q}`, err.Error())
		return
	}
	log.Print(line)
}

func sensitiveKey(key string) bool {
	key = strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(key, "-", "_"), " ", "_"))
	for _, part := range []string{"password", "secret", "token", "credential", "private_key", "access_key", "authorization"} {
		if strings.Contains(key, part) {
			return true
		}
	}
	return false
}
