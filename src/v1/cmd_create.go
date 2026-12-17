package main

import (
	"fmt"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
	"github.com/kate-makarova/cuento-cli/pkg/pipelines"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── CREATE ───────────────────────────────────────────────────────────────────

// runCreate runs the full initial setup. When resumeFrom > 0 and resumeCfg is set,
// input prompts are skipped and steps before resumeFrom are marked as already done.
func runCreate(app *AppConfig, resumeFrom int, resumeCfg *Config) {
	cfg := &Config{}

	if resumeCfg != nil {
		// Resume: restore all saved inputs.
		*cfg = *resumeCfg
		fmt.Printf("  Resuming setup from step %d...\n\n", resumeFrom)
	} else {
		cfg.ProjectName = cli.PromptDefault("Project name", "cuento")
		fmt.Println()
		saved := app.Projects[cfg.ProjectName]

		if saved != nil && saved.SetupStep == -1 {
			fmt.Println(cli.Yellow("  ⚠  This project was already set up successfully."))
			fmt.Println(cli.Yellow("     All steps have been completed. Running setup again will re-execute everything."))
			fmt.Println()
			if !cli.Confirm("Proceed anyway?") {
				return
			}
			fmt.Println()
		}

		collectGitHub(cfg, saved)
		collectServer(cfg, saved)

		savedDomain := ""
		if saved != nil {
			savedDomain = saved.Domain
		}
		cfg.Domain = cli.PromptDefault("Domain name (e.g. example.com)", savedDomain)
		fmt.Println()
		collectDatabase(cfg, saved)

		fmt.Print("  Generating SSH key pair... ")
		var err error
		cfg.SSHPrivateKey, cfg.SSHPublicKey, err = server.GenerateSSHKeyPair()
		if err != nil {
			cli.FatalExit(cli.Red("failed: " + err.Error()))
		}
		fmt.Println(cli.Green("done"))
		fmt.Println()

		// Persist inputs and mark setup as started (step 1 = next to run).
		saveConfig(app, cfg.ProjectName, cfg)
		app.Projects[cfg.ProjectName].SetupStep = 1
		updateSetupStep(cfg.ProjectName, 1)
	}

	var remote *server.Remote

	cli.RunSteps([]cli.Step{
		{
			Name: "Ensure GitHub CLI is installed",
			Fn: func() error {
				if gh.Installed() {
					v, _ := cli.LocalOutput("gh", "--version")
					fmt.Printf("   already installed: %s\n", strings.SplitN(v, "\n", 2)[0])
					return nil
				}
				return gh.Install()
			},
		},
		{
			Name: "Authenticate with GitHub",
			Fn:   func() error { return authGitHub(cfg) },
		},
		{
			Name: "Fork backend repository",
			Fn: func() error {
				fmt.Printf("   %s → %s\n", upstreamBackend, cfg.BackendFork)
				return gh.Fork(upstreamBackend, cfg.ProjectName+"-backend")
			},
		},
		{
			Name: "Fork frontend repository",
			Fn: func() error {
				fmt.Printf("   %s → %s\n", upstreamFrontend, cfg.FrontendFork)
				return gh.Fork(upstreamFrontend, cfg.ProjectName+"-frontend")
			},
		},
		{
			Name: "Update workflows in forks",
			Fn: func() error {
				if err := gh.UpdateFile(cfg.BackendFork, ".github/workflows/deploy.yml",
					"main", "Configure workflow for release branch", backendWorkflow(cfg.ProjectName)); err != nil {
					return fmt.Errorf("backend: %w", err)
				}
				if err := gh.UpdateFile(cfg.FrontendFork, ".github/workflows/main.yml",
					"main", "Configure workflow for release branch", frontendWorkflow(cfg.ProjectName)); err != nil {
					return fmt.Errorf("frontend: %w", err)
				}
				// Disable the upstream dev pipelines so writes to main don't trigger dev deploys.
				if err := gh.UpdateFile(cfg.BackendFork, ".github/workflows/deploy-dev.yml",
					"main", "Disable dev pipeline in fork", devWorkflowDisabled); err != nil {
					return fmt.Errorf("backend dev pipeline: %w", err)
				}
				if err := gh.UpdateFile(cfg.FrontendFork, ".github/workflows/deploy-dev.yml",
					"main", "Disable dev pipeline in fork", devWorkflowDisabled); err != nil {
					return fmt.Errorf("frontend dev pipeline: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/workflows/sonic.yml",
					"main", "Add Sonic install workflow", pipelines.SonicWorkflow); err != nil {
					return fmt.Errorf("sonic workflow: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/sonic/sonic.cfg",
					"main", "Add Sonic config", pipelines.SonicCfg); err != nil {
					return fmt.Errorf("sonic config: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/sonic/sonic.service",
					"main", "Add Sonic service file", pipelines.SonicService); err != nil {
					return fmt.Errorf("sonic service: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/workflows/qdrant.yml",
					"main", "Add Qdrant install workflow", pipelines.QdrantWorkflow); err != nil {
					return fmt.Errorf("qdrant workflow: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/qdrant/qdrant.service",
					"main", "Add Qdrant service file", pipelines.QdrantService); err != nil {
					return fmt.Errorf("qdrant service: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/workflows/nginx-image-hosting.yml",
					"main", "Add nginx image hosting workflow", pipelines.NginxWorkflow); err != nil {
					return fmt.Errorf("nginx-image-hosting workflow: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/nginx-image-hosting/nginx.conf",
					"main", "Add nginx image hosting main config", pipelines.NginxMainConf); err != nil {
					return fmt.Errorf("nginx-image-hosting config: %w", err)
				}
				if err := gh.UpdateFile(cfg.BackendFork, ".github/nginx-image-hosting/image-hosting.conf",
					"main", "Add nginx image hosting site config", pipelines.NginxSiteConf); err != nil {
					return fmt.Errorf("nginx-image-hosting site config: %w", err)
				}
				return gh.UpdateFile(cfg.BackendFork, ".github/nginx-image-hosting/nginx-image-hosting.service",
					"main", "Add nginx image hosting service file", pipelines.NginxServiceFile)
			},
		},
		{
			Name: "Create release and monitor branches in forks",
			Fn: func() error {
				for _, fork := range []string{cfg.BackendFork, cfg.FrontendFork} {
					fmt.Printf("   %s → release\n", fork)
					if err := gh.CreateBranch(fork, trackBranch, "main"); err != nil {
						return err
					}
				}
				fmt.Printf("   %s → monitor\n", cfg.FrontendFork)
				if err := gh.CreateBranch(cfg.FrontendFork, "monitor", "main"); err != nil {
					return err
				}
				if err := gh.MergeUpstream(cfg.FrontendFork, "monitor"); err != nil {
					return err
				}
				if err := gh.UpdateFile(cfg.FrontendFork, ".github/workflows/monitor.yml",
					"main", "Add monitor deployment workflow", frontendMonitorWorkflow(cfg.ProjectName)); err != nil {
					return err
				}
				return gh.UpdateFile(cfg.FrontendFork, ".github/workflows/monitor.yml",
					"monitor", "Add monitor deployment workflow", frontendMonitorWorkflow(cfg.ProjectName))
			},
		},
		{
			Name: "Set GitHub Actions secrets",
			Fn: func() error {
				for _, repo := range []string{cfg.BackendFork, cfg.FrontendFork} {
					if err := gh.SetSecret(repo, "DROPLET_IP", []byte(cfg.ServerIP)); err != nil {
						return fmt.Errorf("%s DROPLET_IP: %w", repo, err)
					}
					if err := gh.SetSecret(repo, "SSH_PRIVATE_KEY", cfg.SSHPrivateKey); err != nil {
						return fmt.Errorf("%s SSH_PRIVATE_KEY: %w", repo, err)
					}
				}
				return nil
			},
		},
		{
			Name:   "Connect to server",
			Always: true,
			Fn: func() error {
				var err error
				remote, err = server.Connect(cfg.ServerIP, cfg.SSHUser, cfg.SSHPass, cfg.SudoPass)
				return err
			},
		},
		{Name: "Update system", Fn: func() error { return remote.Run(`apt update && apt upgrade -y`) }},
		{Name: "Install dependencies", Fn: func() error {
			return remote.Run(`apt install -y curl git ufw debian-keyring debian-archive-keyring apt-transport-https`)
		}},
		{Name: "Install MariaDB", Fn: func() error {
			return remote.Run(`apt install -y mariadb-server && systemctl start mariadb && systemctl enable mariadb`)
		}},
		{Name: "Secure MariaDB", Fn: func() error {
			input := fmt.Sprintf("\ny\n%s\n%s\ny\ny\ny\ny\n", cfg.DBRootPass, cfg.DBRootPass)
			return remote.RunWithInput(`mysql_secure_installation`, input)
		}},
		{Name: "Create database and user", Fn: func() error {
			sql := fmt.Sprintf(
				"CREATE DATABASE IF NOT EXISTS %s;\n"+
					"CREATE USER IF NOT EXISTS '%s'@'localhost' IDENTIFIED BY '%s';\n"+
					"GRANT ALL PRIVILEGES ON %s.* TO '%s'@'localhost';\n"+
					"FLUSH PRIVILEGES;\n",
				cfg.DBName, cfg.DBUser, cfg.DBPass, cfg.DBName, cfg.DBUser)
			return remote.RunWithInput(fmt.Sprintf(`mysql -u root -p%s`, cfg.DBRootPass), sql)
		}},
		{
			Name: "Import default tables",
			Fn: func() error {
				fmt.Println("   Fetching SQL from GitHub...")
				sql, err := gh.ReadFile(upstreamBackend, sqlFile, trackBranch)
				if err != nil {
					return err
				}
				return remote.RunWithInput(
					fmt.Sprintf(`mysql -u root -p%s %s`, cfg.DBRootPass, cfg.DBName), sql)
			},
		},
		{Name: "Install Caddy", Fn: func() error {
			return remote.Run(`
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' | gpg --dearmor -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' | tee /etc/apt/sources.list.d/caddy-stable.list
apt update && apt install -y caddy`)
		}},
		// files-archive is beside the public directory, where the backend keeps the forum files
		// archive admins download from the Backup page; Caddy does not serve it.
		{Name: "Create app directories", Fn: func() error {
			return remote.Run(`
mkdir -p /var/www/frontend /var/www/backend /var/www/files-archive
chown -R www-data:www-data /var/www/frontend
chown -R cuento:cuento /var/www/backend /var/www/files-archive
chmod -R 755 /var/www
chmod 750 /var/www/files-archive`)
		}},
		{
			Name: "Configure Caddy",
			Fn: func() error {
				caddyfile := caddyfileFor(cfg.Domain)
				if err := remote.WriteFile(caddyfile, "/etc/caddy/Caddyfile"); err != nil {
					return err
				}
				return remote.Run(`systemctl reload caddy`)
			},
		},
		{Name: "Create system user", Fn: func() error {
			return remote.Run(`id cuento &>/dev/null || useradd -r -s /bin/false cuento
usermod -aG www-data cuento`)
		}},
		{
			Name: "Install backend systemd service",
			Fn: func() error {
				jwtSecret, err := server.GenerateSecret()
				if err != nil {
					return err
				}
				unit := backendUnitFor(cfg.DBUser, cfg.DBPass, cfg.DBName, jwtSecret)
				if err := remote.WriteFile(unit, "/etc/systemd/system/cuento-backend.service"); err != nil {
					return err
				}
				return remote.Run(`systemctl daemon-reload && systemctl enable cuento-backend`)
			},
		},
		{Name: "Configure firewall", Fn: func() error {
			return remote.Run(`ufw allow 22 && ufw allow 80 && ufw allow 443 && ufw --force enable`)
		}},
		{
			Name: "Upload SSH public key to server",
			Fn: func() error {
				pubKey := strings.TrimSpace(string(cfg.SSHPublicKey))
				return remote.Run(fmt.Sprintf(`
mkdir -p ~/.ssh && chmod 700 ~/.ssh
echo '%s' >> ~/.ssh/authorized_keys
chmod 600 ~/.ssh/authorized_keys`, pubKey))
			},
		},
		{
			Name: "Trigger Sonic install pipeline",
			Fn: func() error {
				if err := gh.DispatchWorkflow(cfg.BackendFork, "sonic.yml", "main"); err != nil {
					return err
				}
				fmt.Println(cli.Cyan("   The search engine is being installed in the background and will be ready in 10–15 minutes."))
				return nil
			},
		},
		{
			Name: "Trigger Qdrant install pipeline",
			Fn: func() error {
				if err := gh.DispatchWorkflow(cfg.BackendFork, "qdrant.yml", "main"); err != nil {
					return err
				}
				fmt.Println(cli.Cyan("   Qdrant is being installed in the background and will be ready in a few minutes."))
				return nil
			},
		},
		{
			Name: "Trigger nginx image hosting pipeline",
			Fn: func() error {
				if err := gh.DispatchWorkflow(cfg.BackendFork, "nginx-image-hosting.yml", "main"); err != nil {
					return err
				}
				fmt.Println(cli.Cyan("   Nginx image hosting is being set up in the background (builds from source, takes ~10 minutes)."))
				return nil
			},
		},
	}, resumeFrom, func(completedStep int) {
		// Persist progress: next step to run = completedStep + 1.
		updateSetupStep(cfg.ProjectName, completedStep+1)
	})

	if remote != nil {
		remote.Close()
	}

	// Final config save, then mark setup complete.
	saveConfig(app, cfg.ProjectName, cfg)
	updateSetupStep(cfg.ProjectName, -1)

	fmt.Println()
	fmt.Printf("  Backend  → github.com/%s\n", cfg.BackendFork)
	fmt.Printf("  Frontend → github.com/%s\n", cfg.FrontendFork)
	fmt.Printf("  Site     → https://%s  (live once pipelines finish)\n", cfg.Domain)
	fmt.Println()
	fmt.Println(cli.Yellow("  Recommended next steps:"))
	fmt.Println(cli.Yellow("    1. Import default permissions"))
	fmt.Println(cli.Yellow("    2. Add a system user for the initial configuration"))
	fmt.Println()
}

// backendUnitFor returns the systemd unit the create wizard installs for the backend.
func backendUnitFor(dbUser, dbPass, dbName, jwtSecret string) string {
	return fmt.Sprintf(`[Unit]
Description=Cuento Backend Service
After=network.target mariadb.service

[Service]
User=cuento
Group=cuento
WorkingDirectory=/var/www/backend
ExecStart=/var/www/backend/cuento-backend
Restart=always
RestartSec=5
Environment="GIN_MODE=release"
Environment="DB_USER=%s"
Environment="DB_PASSWORD=%s"
Environment="DB_HOST=localhost"
Environment="DB_PORT=3306"
Environment="DB_NAME=%s"
Environment="JWT_SECRET=%s"

[Install]
WantedBy=multi-user.target
`, dbUser, dbPass, dbName, jwtSecret)
}

// caddyfileFor returns the Caddyfile the create wizard installs for domain.
func caddyfileFor(domain string) string {
	return fmt.Sprintf(`{
    servers {
        metrics
    }
}

%s {
    handle /ws {
        reverse_proxy 127.0.0.1:8080 {
            flush_interval -1
            transport http {
                keepalive off
            }
        }
    }

    # 1. API first (Specific path)
    handle /api/* {
        uri strip_prefix /api
        reverse_proxy 127.0.0.1:8080
    }

    # 2. Backend static files
    handle /backend/* {
        root * /var/www/backend
        file_server
    }

    # 3. Frontend (The "Catch-all")
    handle {
        root * /var/www/frontend
        # Compress static assets only: /api has streaming (text/event-stream) endpoints
        encode zstd gzip
        file_server
        # Essential for Angular routing
        try_files {path} /index.html
    }
}
`, domain)
}
