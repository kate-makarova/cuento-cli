package main

import (
	"strings"
	"testing"
)

// caddyBlock returns the Caddyfile block that starts at the line containing header.
func caddyBlock(t *testing.T, caddyfile, header string) string {
	t.Helper()
	start := strings.Index(caddyfile, header)
	if start == -1 {
		t.Fatalf("Caddyfile has no %q block", header)
	}
	depth := 0
	for i := start; i < len(caddyfile); i++ {
		switch caddyfile[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return caddyfile[start : i+1]
			}
		}
	}
	t.Fatalf("unterminated %q block", header)
	return ""
}

func TestCaddyfileFor_CompressesOnlyFrontend(t *testing.T) {
	t.Parallel()
	caddyfile := caddyfileFor("forum.example.com")

	tests := []struct {
		name         string
		header       string
		wantCompress bool
	}{
		{"frontend static files", "handle {", true},
		{"websocket", "handle /ws {", false},
		{"api with streaming endpoints", "handle /api/* {", false},
		{"backend uploads", "handle /backend/* {", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Contains(caddyBlock(t, caddyfile, tt.header), "encode zstd gzip")
			if got != tt.wantCompress {
				t.Errorf("block %q compressed = %v, want %v", tt.header, got, tt.wantCompress)
			}
		})
	}
}

func TestCaddyfileFor_UsesDomain(t *testing.T) {
	t.Parallel()
	if !strings.Contains(caddyfileFor("forum.example.com"), "\nforum.example.com {\n") {
		t.Errorf("Caddyfile does not open a site block for the given domain")
	}
}
