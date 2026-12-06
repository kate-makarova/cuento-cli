package server

import (
	"encoding/hex"
	"testing"
)

func TestGenerateSecret_RandomHex(t *testing.T) {
	t.Parallel()
	a, err := GenerateSecret()
	if err != nil {
		t.Fatalf("GenerateSecret() error = %v", err)
	}
	b, err := GenerateSecret()
	if err != nil {
		t.Fatalf("GenerateSecret() error = %v", err)
	}
	// The backend refuses JWT secrets shorter than 32 characters.
	if len(a) != 64 {
		t.Errorf("len = %d, want 64", len(a))
	}
	if _, err := hex.DecodeString(a); err != nil {
		t.Errorf("secret %q is not hex: %v", a, err)
	}
	if a == b {
		t.Errorf("two secrets are equal: %q", a)
	}
}
