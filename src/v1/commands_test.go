package main

import (
	"errors"
	"testing"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
)

func TestParseCommand_Valid(t *testing.T) {
	t.Parallel()
	projects := map[string]*ProjectConfig{"dominion": {}}

	tests := []struct {
		name string
		args []string
		want command
	}{
		{"help", []string{"help"}, command{name: "help"}},
		{"help flag", []string{"--help"}, command{name: "help"}},
		{"version", []string{"version"}, command{name: "version"}},
		{"list", []string{"list"}, command{name: "list"}},
		{"update", []string{"update", "--project", "dominion"}, command{name: "update", project: "dominion"}},
		{"update with migration", []string{"update", "--project=dominion", "--apply-migration"}, command{name: "update", project: "dominion", applyMigration: true}},
		{"diagnostics", []string{"diagnostics", "--project", "dominion"}, command{name: "diagnostics", project: "dominion"}},
		{"diagnostics json", []string{"diagnostics", "--project", "dominion", "--json"}, command{name: "diagnostics", project: "dominion", asJSON: true}},
		{"reset pipeline", []string{"reset-pipeline", "--project", "dominion"}, command{name: "reset-pipeline", project: "dominion"}},
		{"set JWT secret", []string{"set-jwt-secret", "--project", "dominion"}, command{name: "set-jwt-secret", project: "dominion"}},
		{"remove old columns", []string{"remove-old-columns", "--project", "dominion"}, command{name: "remove-old-columns", project: "dominion"}},
		{"remove old columns applied", []string{"remove-old-columns", "--project", "dominion", "--apply"}, command{name: "remove-old-columns", project: "dominion", apply: true}},
		{"download files", []string{"download-files", "--project", "dominion"}, command{name: "download-files", project: "dominion"}},
		{"download files to a file", []string{"download-files", "--project", "dominion", "--output", "/tmp/f.tar.gz"}, command{name: "download-files", project: "dominion", output: "/tmp/f.tar.gz"}},
		{"recount totals", []string{"recount-totals", "--project", "dominion"}, command{name: "recount-totals", project: "dominion"}},
		{"restore check", []string{"restore", "--project", "dominion", "--dump", "d.sql"}, command{name: "restore", project: "dominion", dump: "d.sql"}},
		{"restore files", []string{"restore", "--project", "dominion", "--files", "f.tar.gz", "--apply"}, command{name: "restore", project: "dominion", files: "f.tar.gz", apply: true}},
		{"restore both", []string{"restore", "--project", "dominion", "--dump", "d.sql.gz", "--files", "f.tar.gz"}, command{name: "restore", project: "dominion", dump: "d.sql.gz", files: "f.tar.gz"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseCommand(tt.args, projects)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("expected %+v, got %+v", tt.want, got)
			}
		})
	}
}

func TestParseCommand_UsageErrors(t *testing.T) {
	t.Parallel()
	projects := map[string]*ProjectConfig{"dominion": {}}

	tests := []struct {
		name string
		args []string
	}{
		{"no command", []string{}},
		{"unknown command", []string{"deploy"}},
		{"missing project", []string{"update"}},
		{"unknown project", []string{"update", "--project", "nowhere"}},
		{"unknown flag", []string{"update", "--project", "dominion", "--yes"}},
		{"flag of another command", []string{"update", "--project", "dominion", "--json"}},
		{"extra argument", []string{"reset-pipeline", "--project", "dominion", "now"}},
		{"argument after list", []string{"list", "all"}},
		{"remove old columns without project", []string{"remove-old-columns", "--apply"}},
		{"apply on another command", []string{"diagnostics", "--project", "dominion", "--apply"}},
		{"download files without project", []string{"download-files", "--output", "f.tar.gz"}},
		{"download files output without value", []string{"download-files", "--project", "dominion", "--output"}},
		{"output on another command", []string{"update", "--project", "dominion", "--output", "f.tar.gz"}},
		{"recount totals without project", []string{"recount-totals"}},
		{"recount totals with an apply flag", []string{"recount-totals", "--project", "dominion", "--apply"}},
		{"restore without inputs", []string{"restore", "--project", "dominion", "--apply"}},
		{"restore without project", []string{"restore", "--dump", "d.sql"}},
		{"restore dump without value", []string{"restore", "--project", "dominion", "--dump"}},
		{"dump on another command", []string{"update", "--project", "dominion", "--dump", "d.sql"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseCommand(tt.args, projects)
			var usage usageError
			if !errors.As(err, &usage) {
				t.Errorf("expected a usage error, got %v", err)
			}
		})
	}
}

func TestRunCommand_ExitCodes(t *testing.T) {
	app := &AppConfig{Projects: map[string]*ProjectConfig{
		"dominion":    {},
		"interrupted": {SetupStep: 4},
	}}
	defer func() { cli.NonInteractive = false }()

	tests := []struct {
		name string
		args []string
		want int
	}{
		{"version", []string{"version"}, 0},
		{"list", []string{"list"}, 0},
		{"unknown command", []string{"deploy"}, 2},
		{"unknown project", []string{"update", "--project", "nowhere"}, 2},
		{"interrupted setup", []string{"update", "--project", "interrupted"}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := runCommand(tt.args, app); got != tt.want {
				t.Errorf("expected exit code %d, got %d", tt.want, got)
			}
			if !cli.NonInteractive {
				t.Error("expected commands to switch prompts off")
			}
		})
	}
}
