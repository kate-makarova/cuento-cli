package main

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
	"github.com/kate-makarova/cuento-cli/pkg/schema"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── UPDATE ───────────────────────────────────────────────────────────────────

// migrationDecision is asked once, after the migration SQL has been shown, whether
// to apply it. An error stops the update before anything is merged.
type migrationDecision func() (apply bool, err error)

func confirmMigration() (bool, error) {
	return cli.Confirm("   Apply the migration SQL shown above?"), nil
}

var errMigrationNotApproved = errors.New("a database migration is required; rerun with --apply-migration to apply it")

// flagMigrationDecision is the non-interactive rule: apply only when the flag was
// given, otherwise stop rather than deploy code without its schema change.
func flagMigrationDecision(applyMigration bool) migrationDecision {
	return func() (bool, error) {
		if !applyMigration {
			return false, errMigrationNotApproved
		}
		return true, nil
	}
}

func runUpdate(app *AppConfig, projectName string, saved *ProjectConfig, decide migrationDecision) {
	runUpdateWithBranch(app, projectName, saved, trackBranch, decide)
}

func runUpdateWithBranch(app *AppConfig, projectName string, saved *ProjectConfig, branch string, decide migrationDecision) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	cfg := &Config{}
	cfg.ProjectName = projectName
	cfg.GitHubToken = saved.GitHubToken
	cfg.GitHubUser = saved.GitHubUser
	cfg.BackendFork = saved.GitHubUser + "/" + projectName + "-backend"
	cfg.FrontendFork = saved.GitHubUser + "/" + projectName + "-frontend"
	cfg.ServerIP = saved.ServerIP
	cfg.SSHUser = saved.SSHUser
	cfg.SSHPass = saved.SSHPass
	cfg.SudoPass = saved.SudoPass
	cfg.DBRootPass = saved.DBRootPass
	cfg.DBName = saved.DBName
	cfg.DBUser = saved.DBUser
	cfg.DBPass = saved.DBPass

	if cfg.GitHubToken != "" {
		cmd := exec.Command("gh", "auth", "login", "--with-token")
		cmd.Stdin = strings.NewReader(cfg.GitHubToken + "\n")
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		_ = cmd.Run()
	}

	user, err := cli.LocalOutput("gh", "api", "user", "--jq", ".login")
	if err != nil || user == "" {
		cli.FatalExit(cli.Red("  ✗ Could not resolve GitHub user: " + err.Error()))
	}
	cfg.GitHubUser = user
	cfg.BackendFork = cfg.GitHubUser + "/" + projectName + "-backend"
	cfg.FrontendFork = cfg.GitHubUser + "/" + projectName + "-frontend"

	var remote *server.Remote

	// SQL diff and commit SHAs are computed mid-flow; captured here for later steps.
	var migrationSteps []schema.Step
	var mainGoChanged bool
	var pipelineChanged bool
	var newBackendSHA, newFrontendSHA string

	cli.RunSteps([]cli.Step{
		{
			Name: "Read last deployed backend commit",
			Fn: func() error {
				lastSHA, err := gh.MergeBase(upstreamBackend, cfg.BackendFork, branch)
				if err != nil {
					return fmt.Errorf("could not determine last synced backend commit: %w", err)
				}
				lastSHA = strings.TrimSpace(lastSHA)
				newBackendSHA, err = gh.LatestCommit(upstreamBackend, branch)
				if err != nil {
					return err
				}
				fmt.Printf("   Deployed : %s\n", lastSHA)
				fmt.Printf("   Latest   : %s\n", newBackendSHA)

				if lastSHA == newBackendSHA {
					fmt.Println(cli.Green("   Already up to date — no SQL migration needed."))
					return nil
				}

				// Fetch SQL at both commits and generate migration
				fmt.Println("   Comparing SQL schemas...")
				oldSQL, err := gh.ReadFile(upstreamBackend, sqlFile, lastSHA)
				if err != nil {
					return fmt.Errorf("fetching SQL at deployed commit: %w", err)
				}
				newSQL, err := gh.ReadFile(upstreamBackend, sqlFile, newBackendSHA)
				if err != nil {
					return fmt.Errorf("fetching SQL at latest commit: %w", err)
				}

				migrationSteps = schema.GenerateMigration(oldSQL, newSQL)
				if len(migrationSteps) == 0 {
					fmt.Println(cli.Green("   SQL schema unchanged — no migration needed."))
				} else {
					fmt.Println(cli.Yellow("   Migration SQL generated:"))
					fmt.Println()
					for _, step := range migrationSteps {
						for _, line := range strings.Split(strings.TrimSpace(step.Forward), "\n") {
							fmt.Println("   " + line)
						}
						fmt.Println()
					}
				}

				// Check if main.go or .github/ changed
				changedFiles, err := cli.LocalOutput("gh", "api",
					fmt.Sprintf("repos/%s/compare/%s...%s", upstreamBackend, lastSHA, newBackendSHA),
					"--jq", ".files[].filename")
				if err == nil {
					for _, f := range strings.Split(changedFiles, "\n") {
						f = strings.TrimSpace(f)
						if f == "main.go" {
							mainGoChanged = true
						}
						if strings.HasPrefix(f, ".github/") {
							pipelineChanged = true
						}
					}
				}

				return nil
			},
		},
		{
			Name: "Read last deployed frontend commit",
			Fn: func() error {
				lastSHA, err := gh.MergeBase(upstreamFrontend, cfg.FrontendFork, branch)
				if err != nil {
					return fmt.Errorf("could not determine last synced frontend commit: %w", err)
				}
				lastSHA = strings.TrimSpace(lastSHA)
				newFrontendSHA, err = gh.LatestCommit(upstreamFrontend, branch)
				if err != nil {
					return err
				}
				fmt.Printf("   Deployed : %s\n", lastSHA)
				fmt.Printf("   Latest   : %s\n", newFrontendSHA)
				if lastSHA == newFrontendSHA {
					fmt.Println(cli.Green("   Already up to date."))
					return nil
				}
				changedFiles, err := cli.LocalOutput("gh", "api",
					fmt.Sprintf("repos/%s/compare/%s...%s", upstreamFrontend, lastSHA, newFrontendSHA),
					"--jq", ".files[].filename")
				if err == nil {
					for _, f := range strings.Split(changedFiles, "\n") {
						if strings.HasPrefix(strings.TrimSpace(f), ".github/") {
							pipelineChanged = true
							break
						}
					}
				}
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
			Name: "Run database migration",
			Fn: func() error {
				if len(migrationSteps) == 0 {
					fmt.Println("   Nothing to migrate.")
					return nil
				}
				apply, err := decide()
				if err != nil {
					return err
				}
				if !apply {
					fmt.Println(cli.Yellow("   Skipped by user."))
					return nil
				}
				mysqlCmd := fmt.Sprintf(`MYSQL_PWD='%s' mysql -u %s %s`, cfg.DBPass, cfg.DBUser, cfg.DBName)
				fmt.Printf("   Applying %d steps...\n", len(migrationSteps))
				return schema.Apply(schema.ExecFunc(func(sql string) error {
					return remote.RunWithInput(mysqlCmd, sql)
				}), migrationSteps)
			},
		},
		{
			Name: "Merge upstream into backend fork",
			Fn: func() error {
				return gh.MergeUpstream(cfg.BackendFork, branch)
			},
		},
		{
			Name: "Merge upstream into frontend fork",
			Fn: func() error {
				return gh.MergeUpstream(cfg.FrontendFork, branch)
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.Close()
	}

	if mainGoChanged {
		fmt.Println(cli.Yellow("  ⚠  main.go changed — new API endpoints may have been added."))
		fmt.Println(cli.Yellow("     Consider running \"Import default permissions\" again to cover them."))
		fmt.Println(cli.Yellow("     (INSERT IGNORE is safe to run multiple times — existing rows are skipped.)"))
		fmt.Println()
	}
	if pipelineChanged {
		fmt.Println(cli.Yellow("  ⚠  .github/ changed — deployment workflows may have been updated upstream."))
		fmt.Println(cli.Yellow("     Consider running \"Reset deployment pipeline\" to apply the changes."))
		fmt.Println()
	}
	fmt.Println()
}
