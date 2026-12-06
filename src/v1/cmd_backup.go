package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── DATABASE BACKUP ──────────────────────────────────────────────────────────

func runDatabaseBackup(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	filename := fmt.Sprintf("%s-backup-%s.sql", projectName, time.Now().Format("2006-01-02-15-04-05"))
	var dump string
	var remote *server.Remote

	cli.RunSteps([]cli.Step{
		{
			Name: "Connect to server",
			Fn: func() error {
				var err error
				remote, err = server.Connect(saved.ServerIP, saved.SSHUser, saved.SSHPass, saved.SudoPass)
				return err
			},
		},
		{
			Name: "Run mysqldump",
			Fn: func() error {
				var err error
				dump, err = remote.RunWithOutput(
					fmt.Sprintf(`MYSQL_PWD='%s' mysqldump -u %s %s`, saved.DBPass, saved.DBUser, saved.DBName),
					"",
				)
				return err
			},
		},
		{
			Name: "Save backup locally",
			Fn: func() error {
				if err := os.WriteFile(filename, []byte(dump), 0600); err != nil {
					return err
				}
				abs, _ := filepath.Abs(filename)
				fmt.Printf("   Saved to %s\n", abs)
				return nil
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.Close()
	}

	fmt.Println()
}
