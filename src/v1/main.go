package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"sort"
	"strconv"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
)

// ─── Upstream repos ───────────────────────────────────────────────────────────

const (
	upstreamBackend  = "kate-makarova/cuento-backend"
	upstreamFrontend = "kate-makarova/cuento-frontend"
	trackBranch      = "release"
	sqlFile          = "src/Install/default_tables.sql"
)

// ─── Banner & main ────────────────────────────────────────────────────────────

func printBanner() {
	fmt.Println()
	fmt.Println(cli.Bold(cli.Blue("╔══════════════════════════════════════╗")))
	fmt.Println(cli.Bold(cli.Blue(fmt.Sprintf("║         Cuento CLI %-18s║", cliVersion))))
	fmt.Println(cli.Bold(cli.Blue("╚══════════════════════════════════════╝")))
	fmt.Println()
}

func main() {
	if len(os.Args) > 1 {
		os.Exit(runCommand(os.Args[1:], loadConfig()))
	}

	printBanner()

	app := loadConfig()

	for {
		// Build sorted list of existing project names.
		projects := make([]string, 0, len(app.Projects))
		for name := range app.Projects {
			projects = append(projects, name)
		}
		sort.Strings(projects)

		if len(projects) > 0 {
			fmt.Println(cli.Bold("Select a project:"))
		} else {
			fmt.Println(cli.Bold("No existing projects found."))
		}
		fmt.Println()

		for i, name := range projects {
			fmt.Printf("  %d. %s\n", i+1, name)
		}
		addNewIdx := len(projects) + 1
		exitIdx := len(projects) + 2
		fmt.Printf("  %d. Add new project\n", addNewIdx)
		fmt.Printf("  %d. Exit\n", exitIdx)
		fmt.Println()

		choice := cli.PromptRequired("Enter choice")
		fmt.Println()

		n, err := strconv.Atoi(choice)
		if err != nil || n < 1 || n > exitIdx {
			fmt.Println(cli.Red("Invalid choice."))
			continue
		}

		if n == exitIdx {
			return
		}

		if n == addNewIdx {
			runCreate(app, 0, nil)
			app = loadConfig()
			continue
		}

		name := projects[n-1]
		saved := app.Projects[name]

		// If setup was interrupted mid-way, offer to resume before showing the normal menu.
		if saved.SetupStep > 0 {
			fmt.Printf(cli.Yellow("  ⚠  Setup was interrupted (completed %d steps).\n"), saved.SetupStep-1)
			if cli.Confirm("Resume setup from where it left off?") {
				resumeCfg := &Config{
					ProjectName:  name,
					GitHubToken:  saved.GitHubToken,
					GitHubUser:   saved.GitHubUser,
					BackendFork:  saved.GitHubUser + "/" + name + "-backend",
					FrontendFork: saved.GitHubUser + "/" + name + "-frontend",
					ServerIP:     saved.ServerIP,
					SSHUser:      saved.SSHUser,
					SSHPass:      saved.SSHPass,
					SudoPass:     saved.SudoPass,
					Domain:       saved.Domain,
					DBRootPass:   saved.DBRootPass,
					DBName:       saved.DBName,
					DBUser:       saved.DBUser,
					DBPass:       saved.DBPass,
				}
				if saved.SSHPrivKey != "" {
					resumeCfg.SSHPrivateKey, _ = base64.StdEncoding.DecodeString(saved.SSHPrivKey)
				}
				if saved.SSHPubKey != "" {
					resumeCfg.SSHPublicKey, _ = base64.StdEncoding.DecodeString(saved.SSHPubKey)
				}
				runCreate(app, saved.SetupStep, resumeCfg)
				app = loadConfig()
				continue
			}
			fmt.Println()
		}

		fmt.Printf(cli.Bold("Project: %s\n"), name)
		fmt.Println()
		fmt.Println("  1. Update")
		fmt.Println("  2. Add user")
		fmt.Println("  3. Import default permissions")
		fmt.Println("  4. Reset deployment pipeline")
		fmt.Println("  5. Database diagnostics")
		fmt.Println("  6. Search engine diagnostics")
		fmt.Println("  7. Update GitHub token")
		fmt.Println("  8. Deploy monitoring branch")
		fmt.Println("  9. Set superuser")
		fmt.Println("  10. Database backup")
		fmt.Println("  11. Set JWT secret")
		fmt.Println("  12. Remove old columns")
		fmt.Println("  13. Download static files")
		fmt.Println("  14. Recount forum totals")
		fmt.Println("  15. Restore from backup (database dump and/or files archive)")
		fmt.Println()

		action := cli.PromptRequired("Enter choice")
		fmt.Println()

		switch action {
		case "1":
			runUpdate(app, name, saved, confirmMigration)
		case "2":
			runAddUser(app, name, saved)
		case "3":
			runImportPermissions(app, name, saved)
		case "4":
			runResetPipeline(app, name, saved)
		case "5":
			runDiagnostics(app, name, saved)
		case "6":
			runSonicDiagnostics(app, name, saved)
		case "7":
			runUpdateToken(app, name, saved)
			saved = app.Projects[name]
		case "8":
			runDeployMonitorPipeline(app, name, saved)
		case "9":
			runSetSuperuser(app, name, saved)
		case "10":
			runDatabaseBackup(app, name, saved)
		case "11":
			runSetJWTSecret(app, name, saved)
		case "12":
			runOldColumns(name, saved, confirmDropColumns)
		case "13":
			runDownloadFiles(name, saved, "")
		case "14":
			runRecountTotals(name, saved)
		case "15":
			if in, ok := promptRestoreInputs(); ok {
				runRestore(name, saved, in, confirmRestore)
			}
		default:
			fmt.Println(cli.Red("Invalid choice."))
		}
	}
}
