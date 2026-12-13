package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// runRecountScript runs recountTotalsScript against a fake unit and backend binary in dir.
// The fake binary prints its arguments, its working directory and the DB variables it got.
func runRecountScript(t *testing.T, dir, binary string) (stdout, stderr string, exitCode int) {
	t.Helper()
	unitPath := filepath.Join(dir, "cuento-backend.service")
	unit := "[Service]\nUser=cuento\nWorkingDirectory=/var/www/backend\n" +
		"Environment=\"GIN_MODE=release\"\n" +
		"Environment=\"DB_NAME=cuento forum\"\n" +
		"Environment=\"DB_PASSWORD=p@ss w=rd\"\n" +
		"\n[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile(unitPath, []byte(unit), 0644); err != nil {
		t.Fatal(err)
	}
	backendDir := filepath.Join(dir, "backend")
	if err := os.MkdirAll(backendDir, 0755); err != nil {
		t.Fatal(err)
	}
	if binary != "" {
		if err := os.WriteFile(filepath.Join(backendDir, "cuento-backend"), []byte(binary), 0755); err != nil {
			t.Fatal(err)
		}
	}
	script := strings.NewReplacer(
		"/etc/systemd/system/cuento-backend.service", unitPath,
		"/var/www/backend", backendDir,
	).Replace(recountTotalsScript())

	cmd := exec.Command("sh", "-c", script)
	var out, errOut strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		exitCode = exit.ExitCode()
	} else if err != nil {
		t.Fatalf("running script: %v", err)
	}
	return out.String(), errOut.String(), exitCode
}

const fakeNewBackend = `#!/bin/sh
# supports: recount-totals
echo "args=$*"
echo "pwd=$(pwd)"
echo "name=$DB_NAME"
echo "password=$DB_PASSWORD"
echo "gin=$GIN_MODE"
`

func TestRecountTotalsScript_RunsBackendWithUnitEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	dir := t.TempDir()
	out, errOut, code := runRecountScript(t, dir, fakeNewBackend)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"args=recount-totals",
		"pwd=" + filepath.Join(dir, "backend"),
		"name=cuento forum",
		"password=p@ss w=rd",
		"gin=release",
	} {
		if !strings.Contains(out, want+"\n") {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestRecountTotalsScript_RefusesOldOrMissingBackend(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	tests := []struct {
		name     string
		binary   string
		wantCode int
		wantErr  string
	}{
		{"backend without the command", "#!/bin/sh\necho SERVER STARTED\n", recountTooOldExit, "no recount-totals command"},
		{"no backend binary", "", 3, "not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, code := runRecountScript(t, t.TempDir(), tt.binary)
			if code != tt.wantCode {
				t.Errorf("exit %d, want %d", code, tt.wantCode)
			}
			if !strings.Contains(errOut, tt.wantErr) {
				t.Errorf("stderr %q lacks %q", errOut, tt.wantErr)
			}
			if out != "" {
				t.Errorf("the binary ran: %q", out)
			}
		})
	}
}

func TestParseRecountReport(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		out     string
		want    int
		wantErr string
	}{
		{"report", `{"totals":[{"name":"total_user_number","old":12,"new":9},{"name":"last_user","old":3,"new":3}]}` + "\n", 2, ""},
		{"not JSON", "SERVER STARTED\n", 0, "unexpected output"},
		{"empty report", `{"totals":[]}`, 0, "no totals"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseRecountReport(tt.out)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || len(got) != tt.want {
				t.Fatalf("got %d totals, err %v; want %d", len(got), err, tt.want)
			}
			if got[0] != (totalChange{Name: "total_user_number", Old: 12, New: 9}) {
				t.Errorf("first total = %+v", got[0])
			}
		})
	}
}

func TestFormatTotals(t *testing.T) {
	t.Parallel()
	got := formatTotals([]totalChange{
		{Name: "total_user_number", Old: 12, New: 9},
		{Name: "total_post_number", Old: 40, New: 40},
		{Name: "some_new_total", Old: 1, New: 2},
	})
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d lines:\n%s", len(lines), got)
	}
	checks := []struct {
		line     string
		contains []string
	}{
		{lines[0], []string{"Users", "12 → 9"}},
		{lines[1], []string{"Posts", "40 → 40", "(unchanged)"}},
		{lines[2], []string{"some_new_total", "1 → 2"}},
	}
	for _, c := range checks {
		for _, want := range c.contains {
			if !strings.Contains(c.line, want) {
				t.Errorf("line %q lacks %q", c.line, want)
			}
		}
	}
	if strings.Contains(lines[0], "unchanged") {
		t.Errorf("changed total marked unchanged: %q", lines[0])
	}
}
