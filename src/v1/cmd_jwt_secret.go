package main

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

// ─── SET JWT SECRET ───────────────────────────────────────────────────────────

// generateJWTSecret returns 32 random bytes as hex: 64 characters, safe inside sed and systemd quoting.
func generateJWTSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generating JWT secret: %w", err)
	}
	return hex.EncodeToString(b), nil
}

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
		fatalExit(red("  ✗ No saved config for project " + projectName))
	}

	var remote *Remote
	var result string

	runSteps([]step{
		{
			name: "Connect to server",
			fn: func() error {
				client, err := connectSSH(saved.ServerIP, "22", saved.SSHUser, saved.SSHPass)
				if err != nil {
					return err
				}
				remote = &Remote{client: client, sudoPass: saved.SudoPass}
				return nil
			},
		},
		{
			name: "Set JWT_SECRET in systemd service and restart",
			fn: func() error {
				secret, err := generateJWTSecret()
				if err != nil {
					return err
				}
				out, err := remote.runWithOutput(setJWTSecretScript(secret), "")
				result = strings.TrimSpace(out)
				return err
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.client.Close()
	}

	if result == "kept" {
		fmt.Println(cyan("  The backend already has a JWT secret; it was left unchanged."))
	} else {
		fmt.Println(green("  ✓ JWT secret set. The backend restarted; users must log in again."))
	}
	fmt.Println()
}
