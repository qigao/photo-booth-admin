package models

import "github.com/google/uuid"

// NewID generates a new UUID string
func NewID() string {
	return uuid.New().String()
}
