package main

import (
	"fmt"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── SET JWT SECRET ───────────────────────────────────────────────────────────

// setJWTSecretScript adds JWT_SECRET to the backend service and restarts the backend, unless the
// service already has one: replacing it would log every user out. Prints "added" or "kept".
func setJWTSecretScript(secret string) string {
	return fmt.Sprintf(`unit=/etc/systemd/system/cuento-backend.service
if grep -q '^Environment="JWT_SECRET=' "$unit"; then
  echo kept
else
  sed -i '/^\[Install\]/i Environment="JWT_SECRET=%s"' "$unit"
  systemctl daemon-reload && systemctl restart cuento-backend
  echo added
fi`, secret)
}

func runSetJWTSecret(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	var remote *server.Remote
	var result string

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
			Name: "Set JWT_SECRET in systemd service and restart",
			Fn: func() error {
				secret, err := server.GenerateSecret()
				if err != nil {
					return err
				}
				out, err := remote.RunWithOutput(setJWTSecretScript(secret), "")
				result = strings.TrimSpace(out)
				return err
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.Close()
	}

	if result == "kept" {
		fmt.Println(cli.Cyan("  The backend already has a JWT secret; it was left unchanged."))
	} else {
		fmt.Println(cli.Green("  ✓ JWT secret set. The backend restarted; users must log in again."))
	}
	fmt.Println()
}
