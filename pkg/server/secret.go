package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// GenerateSecret returns 32 random bytes as hex: 64 characters, safe inside sed, shell and systemd quoting.
func GenerateSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating secret: %w", err)
	}
	return hex.EncodeToString(b), nil
}
