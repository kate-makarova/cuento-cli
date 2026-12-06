package main

import (
	"fmt"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
	"github.com/kate-makarova/cuento-cli/pkg/pipelines"
)

// ─── RESET PIPELINE ───────────────────────────────────────────────────────────

func runDeployMonitorPipeline(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	cfg := &Config{}
	cfg.ProjectName = projectName
	cfg.GitHubToken = saved.GitHubToken
	cfg.GitHubUser = saved.GitHubUser
	cfg.FrontendFork = saved.GitHubUser + "/" + projectName + "-frontend"

	cli.RunSteps([]cli.Step{
		{
			Name: "Authenticate with GitHub",
			Fn:   func() error { return authGitHub(cfg) },
		},
		{
			Name: "Merge upstream into frontend monitor branch",
			Fn: func() error {
				return gh.MergeUpstream(cfg.FrontendFork, "monitor")
			},
		},
		{
			Name: "Trigger frontend monitor deployment",
			Fn: func() error {
				return gh.DispatchWorkflow(cfg.FrontendFork, "monitor.yml", "monitor")
			},
		},
	}, 0, nil)

	fmt.Println()
}

func runResetPipeline(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	cfg := &Config{}
	cfg.ProjectName = projectName
	cfg.GitHubToken = saved.GitHubToken

	cli.RunSteps([]cli.Step{
		{
			Name: "Authenticate with GitHub",
			Fn:   func() error { return authGitHub(cfg) },
		},
		{
			Name: "Update backend workflow",
			Fn: func() error {
				return gh.UpdateOnBranches(cfg.BackendFork, ".github/workflows/deploy.yml",
					"Reset deployment workflow", backendWorkflow(cfg.ProjectName), []string{"main", "release"})
			},
		},
		{
			Name: "Update frontend workflow",
			Fn: func() error {
				return gh.UpdateOnBranches(cfg.FrontendFork, ".github/workflows/main.yml",
					"Reset deployment workflow", frontendWorkflow(cfg.ProjectName), []string{"main", "release"})
			},
		},
		// The monitor workflow is rewritten before anything else touches the monitor
		// branch: older forks have a push-triggered monitor.yml, and any push to the
		// branch under it deployed the stale monitor build over production.
		{
			Name: "Update frontend monitor workflow",
			Fn: func() error {
				return gh.UpdateOnBranches(cfg.FrontendFork, ".github/workflows/monitor.yml",
					"Reset monitoring deployment workflow", frontendMonitorWorkflow(cfg.ProjectName), []string{"main", "release", "monitor"})
			},
		},
		{
			Name: "Ensure monitor branch exists in frontend fork",
			Fn: func() error {
				return gh.CreateBranch(cfg.FrontendFork, "monitor", "main")
			},
		},
		{
			Name: "Sync monitor branch with upstream",
			Fn: func() error {
				return gh.MergeUpstream(cfg.FrontendFork, "monitor")
			},
		},
		{
			Name: "Disable dev pipelines in forks",
			Fn: func() error {
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/workflows/deploy-dev.yml",
					"Disable dev pipeline in fork", devWorkflowDisabled, []string{"main"}); err != nil {
					return fmt.Errorf("backend: %w", err)
				}
				return gh.UpdateOnBranches(cfg.FrontendFork, ".github/workflows/deploy-dev.yml",
					"Disable dev pipeline in fork", devWorkflowDisabled, []string{"main"})
			},
		},
		{
			Name: "Update Sonic workflow",
			Fn: func() error {
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/workflows/sonic.yml",
					"Reset Sonic install workflow", pipelines.SonicWorkflow, []string{"main", "release"}); err != nil {
					return fmt.Errorf("sonic workflow: %w", err)
				}
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/sonic/sonic.cfg",
					"Reset Sonic config", pipelines.SonicCfg, []string{"main", "release"}); err != nil {
					return fmt.Errorf("sonic config: %w", err)
				}
				return gh.UpdateOnBranches(cfg.BackendFork, ".github/sonic/sonic.service",
					"Reset Sonic service file", pipelines.SonicService, []string{"main", "release"})
			},
		},
		{
			Name: "Update Qdrant workflow",
			Fn: func() error {
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/workflows/qdrant.yml",
					"Reset Qdrant install workflow", pipelines.QdrantWorkflow, []string{"main", "release"}); err != nil {
					return fmt.Errorf("qdrant workflow: %w", err)
				}
				return gh.UpdateOnBranches(cfg.BackendFork, ".github/qdrant/qdrant.service",
					"Reset Qdrant service file", pipelines.QdrantService, []string{"main", "release"})
			},
		},
		{
			Name: "Update nginx image hosting workflow",
			Fn: func() error {
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/workflows/nginx-image-hosting.yml",
					"Reset nginx image hosting workflow", pipelines.NginxWorkflow, []string{"main", "release"}); err != nil {
					return fmt.Errorf("nginx-image-hosting workflow: %w", err)
				}
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/nginx-image-hosting/nginx.conf",
					"Reset nginx image hosting main config", pipelines.NginxMainConf, []string{"main", "release"}); err != nil {
					return fmt.Errorf("nginx-image-hosting config: %w", err)
				}
				if err := gh.UpdateOnBranches(cfg.BackendFork, ".github/nginx-image-hosting/image-hosting.conf",
					"Reset nginx image hosting site config", pipelines.NginxSiteConf, []string{"main", "release"}); err != nil {
					return fmt.Errorf("nginx-image-hosting site config: %w", err)
				}
				return gh.UpdateOnBranches(cfg.BackendFork, ".github/nginx-image-hosting/nginx-image-hosting.service",
					"Reset nginx image hosting service file", pipelines.NginxServiceFile, []string{"main", "release"})
			},
		},
	}, 0, nil)

	fmt.Println()
}
