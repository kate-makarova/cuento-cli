package main

import (
	"encoding/csv"
	"fmt"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── IMPORT PERMISSIONS ───────────────────────────────────────────────────────

const permissionsFile = "src/Install/permissions.csv"

func runImportPermissions(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	cfg := &Config{}
	cfg.ProjectName = projectName
	cfg.ServerIP = saved.ServerIP
	cfg.SSHUser = saved.SSHUser
	cfg.SSHPass = saved.SSHPass
	cfg.SudoPass = saved.SudoPass
	cfg.DBName = saved.DBName
	cfg.DBUser = saved.DBUser
	cfg.DBPass = saved.DBPass

	var sql string
	var recordCount int
	var remote *server.Remote

	cli.RunSteps([]cli.Step{
		{
			Name: "Fetch permissions from GitHub",
			Fn: func() error {
				fmt.Println("   Fetching permissions.csv from GitHub...")
				content, err := gh.ReadFile(upstreamBackend, permissionsFile, trackBranch)
				if err != nil {
					return err
				}
				records, err := csv.NewReader(strings.NewReader(content)).ReadAll()
				if err != nil {
					return fmt.Errorf("failed to parse permissions.csv: %w", err)
				}
				var stmts strings.Builder
				for _, row := range records[1:] {
					if len(row) < 3 {
						continue
					}
					fmt.Fprintf(&stmts,
						"INSERT IGNORE INTO role_permission (role_id, type, permission) VALUES (%s, %s, '%s');\n",
						row[0], row[1], row[2])
				}
				sql = stmts.String()
				recordCount = len(records) - 1
				return nil
			},
		},
		{
			Name: "Connect to server",
			Fn: func() error {
				var err error
				remote, err = server.Connect(cfg.ServerIP, cfg.SSHUser, cfg.SSHPass, cfg.SudoPass)
				return err
			},
		},
		{
			Name: "Import permissions",
			Fn: func() error {
				fmt.Printf("   Inserting %d permissions into %s...\n", recordCount, cfg.DBName)
				return remote.RunWithInput(
					fmt.Sprintf(`MYSQL_PWD='%s' mysql -u %s %s`, cfg.DBPass, cfg.DBUser, cfg.DBName),
					sql,
				)
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.Close()
	}
	fmt.Println()
}
