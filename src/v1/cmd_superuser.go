package main

import (
	"fmt"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── SET SUPERUSER ────────────────────────────────────────────────────────────

func runSetSuperuser(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	superuserID := cli.PromptRequired("Enter superuser ID")
	fmt.Println()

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
			Name: "Set SUPERUSER_ID in systemd service and restart",
			Fn: func() error {
				script := fmt.Sprintf(
					`sed -i '/^Environment="SUPERUSER_ID=/d' /etc/systemd/system/cuento-backend.service
sed -i '/^\[Install\]/i Environment="SUPERUSER_ID=%s"' /etc/systemd/system/cuento-backend.service
systemctl daemon-reload && systemctl restart cuento-backend`,
					strings.TrimSpace(superuserID),
				)
				return remote.Run(script)
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.Close()
	}

	fmt.Println()
}
