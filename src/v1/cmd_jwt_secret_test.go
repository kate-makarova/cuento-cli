package main

import (
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGenerateJWTSecret_RandomHex(t *testing.T) {
	t.Parallel()
	a, err := generateJWTSecret()
	if err != nil {
		t.Fatalf("generateJWTSecret() error = %v", err)
	}
	b, err := generateJWTSecret()
	if err != nil {
		t.Fatalf("generateJWTSecret() error = %v", err)
	}
	// The backend refuses secrets shorter than 32 characters.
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

const testUnit = `[Unit]
Description=Cuento Backend Service

[Service]
Environment="DB_NAME=cuento"

[Install]
WantedBy=multi-user.target
`

// runJWTScript runs setJWTSecretScript against unitPath with a fake systemctl that logs its calls.
func runJWTScript(t *testing.T, dir, unitPath, secret string) (output, systemctlCalls string) {
	t.Helper()
	script := strings.Replace(setJWTSecretScript(secret), "/etc/systemd/system/cuento-backend.service", unitPath, 1)
	callLog := filepath.Join(dir, "systemctl.log")
	fake := "#!/bin/sh\necho \"$@\" >> " + callLog + "\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(fake), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", script)
	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v\n%s", err, out)
	}
	calls, _ := os.ReadFile(callLog)
	_ = os.Remove(callLog)
	return strings.TrimSpace(string(out)), string(calls)
}

func TestSetJWTSecretScript_AddsOnceThenKeeps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh and sed")
	}
	// Servers run GNU sed. BSD sed (macOS) has no --version and rejects `sed -i '/re/i text'`;
	// run these tests in the golang:alpine container instead.
	if err := exec.Command("sed", "--version").Run(); err != nil {
		t.Skip("needs GNU-compatible sed")
	}
	dir := t.TempDir()
	unitPath := filepath.Join(dir, "cuento-backend.service")
	if err := os.WriteFile(unitPath, []byte(testUnit), 0644); err != nil {
		t.Fatal(err)
	}

	out, calls := runJWTScript(t, dir, unitPath, "first")
	if out != "added" {
		t.Errorf("first run printed %q, want added", out)
	}
	if !strings.Contains(calls, "restart cuento-backend") {
		t.Errorf("first run did not restart the backend; systemctl calls: %q", calls)
	}
	unit, _ := os.ReadFile(unitPath)
	if !strings.Contains(serviceSection(string(unit)), `Environment="JWT_SECRET=first"`) {
		t.Errorf("JWT_SECRET not added to [Service]:\n%s", unit)
	}

	// A second run must not replace the secret: that would log every user out again.
	out, calls = runJWTScript(t, dir, unitPath, "second")
	if out != "kept" {
		t.Errorf("second run printed %q, want kept", out)
	}
	if calls != "" {
		t.Errorf("second run called systemctl: %q", calls)
	}
	unit, _ = os.ReadFile(unitPath)
	if strings.Contains(string(unit), "second") || strings.Count(string(unit), "JWT_SECRET=") != 1 {
		t.Errorf("secret changed on the second run:\n%s", unit)
	}
}

// serviceSection returns the unit text from [Service] up to [Install]: systemd reads every line in between as part of [Service].
func serviceSection(unit string) string {
	start, end := strings.Index(unit, "[Service]"), strings.Index(unit, "[Install]")
	if start < 0 || end < start {
		return ""
	}
	return unit[start:end]
}

func TestBackendUnitFor_HasJWTSecret(t *testing.T) {
	t.Parallel()
	unit := backendUnitFor("u", "p", "cuento", "abc123")
	service := serviceSection(unit)
	if !strings.Contains(service, `Environment="JWT_SECRET=abc123"`) {
		t.Errorf("[Service] section has no JWT_SECRET:\n%s", service)
	}
}
