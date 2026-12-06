package main

import (
	"fmt"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
)

// ─── Common config collectors ─────────────────────────────────────────────────

func collectGitHub(cfg *Config, saved *ProjectConfig) {
	fmt.Println(cli.Bold("GitHub"))
	fmt.Println()
	fmt.Println(cli.Yellow("  Personal Access Token scopes required: repo · workflow · read:org (from admin:org) · admin:public_key"))
	fmt.Println(cli.Yellow("  Create one at: https://github.com/settings/tokens/new"))
	fmt.Println()
	var savedToken string
	if saved != nil {
		savedToken = saved.GitHubToken
	}
	cfg.GitHubToken = cli.PromptPasswordDefault("GitHub Personal Access Token", savedToken)
	fmt.Println()
}

func collectServer(cfg *Config, saved *ProjectConfig) {
	fmt.Println(cli.Bold("Server"))
	fmt.Println()
	savedIP, savedUser, savedSSH, savedSudo := "", "root", "", ""
	if saved != nil {
		savedIP = saved.ServerIP
		savedUser = saved.SSHUser
		savedSSH = saved.SSHPass
		savedSudo = saved.SudoPass
	}
	cfg.ServerIP = cli.PromptDefault("Server IP address", savedIP)
	cfg.SSHUser = cli.PromptDefault("SSH user", savedUser)
	cfg.SSHPass = cli.PromptPasswordDefault("SSH password", savedSSH)
	fmt.Println()
	cfg.SudoPass = cfg.SSHPass
	if saved != nil && savedSudo != savedSSH {
		// Previously had a different sudo pass — ask again.
		cfg.SudoPass = cli.PromptPasswordDefault("Sudo password", savedSudo)
	} else if !cli.Confirm("Use the same password for sudo?") {
		cfg.SudoPass = cli.PromptPasswordDefault("Sudo password", savedSudo)
	}
	fmt.Println()
}

func collectDatabase(cfg *Config, saved *ProjectConfig) {
	fmt.Println(cli.Bold("Database"))
	fmt.Println()
	defRoot, defName, defUser, defPass := "root", "cuento", "cuento", "cuento_password"
	if saved != nil {
		if saved.DBRootPass != "" {
			defRoot = saved.DBRootPass
		}
		if saved.DBName != "" {
			defName = saved.DBName
		}
		if saved.DBUser != "" {
			defUser = saved.DBUser
		}
		if saved.DBPass != "" {
			defPass = saved.DBPass
		}
	}
	cfg.DBRootPass = cli.PromptDefault("MariaDB root password", defRoot)
	cfg.DBName = cli.PromptDefault("Database name", defName)
	cfg.DBUser = cli.PromptDefault("Database user", defUser)
	cfg.DBPass = cli.PromptDefault("Database password", defPass)
	fmt.Println()
	if cfg.DBRootPass == "root" || cfg.DBPass == "cuento_password" {
		fmt.Println(cli.Yellow("  ⚠  Warning: default passwords — change these for production!"))
		fmt.Println()
	}
}

func runUpdateToken(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	fmt.Println(cli.Yellow("  Personal Access Token scopes required: repo · workflow · read:org (from admin:org) · admin:public_key"))
	fmt.Println(cli.Yellow("  Create one at: https://github.com/settings/tokens/new"))
	fmt.Println()

	newToken := cli.PromptPasswordDefault("New GitHub Personal Access Token", "")
	if newToken == "" {
		fmt.Println(cli.Red("  ✗ Token cannot be empty."))
		return
	}
	fmt.Println()

	cfg := &Config{
		ProjectName: projectName,
		GitHubToken: newToken,
		GitHubUser:  saved.GitHubUser,
		ServerIP:    saved.ServerIP,
		SSHUser:     saved.SSHUser,
		SSHPass:     saved.SSHPass,
		SudoPass:    saved.SudoPass,
		Domain:      saved.Domain,
		DBRootPass:  saved.DBRootPass,
		DBName:      saved.DBName,
		DBUser:      saved.DBUser,
		DBPass:      saved.DBPass,
	}

	fmt.Print("▶  " + cli.Bold("Authenticating with GitHub") + "\n")
	if err := authGitHub(cfg); err != nil {
		fmt.Println(cli.Red("   ✗ " + err.Error()))
		return
	}

	saveConfig(app, projectName, cfg)
	fmt.Println(cli.Green("   ✓ Token updated and saved"))
	fmt.Println()
}

func authGitHub(cfg *Config) error {
	user, err := gh.Login(cfg.GitHubToken)
	if err != nil {
		return err
	}
	cfg.GitHubUser = user
	cfg.BackendFork = cfg.GitHubUser + "/" + cfg.ProjectName + "-backend"
	cfg.FrontendFork = cfg.GitHubUser + "/" + cfg.ProjectName + "-frontend"
	fmt.Printf("   Logged in as %s\n", cli.Bold(cfg.GitHubUser))
	return nil
}
