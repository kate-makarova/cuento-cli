package main

import (
	"fmt"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/pipelines"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── SEARCH ENGINE DIAGNOSTICS ────────────────────────────────────────────────

func runSonicDiagnostics(app *AppConfig, projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	cfg := &Config{}
	cfg.ServerIP = saved.ServerIP
	cfg.SSHUser = saved.SSHUser
	cfg.SSHPass = saved.SSHPass
	cfg.SudoPass = saved.SudoPass

	// Connect to server
	fmt.Print("\n▶  " + cli.Bold("Connecting to server") + "\n")
	remote, err := server.Connect(cfg.ServerIP, cfg.SSHUser, cfg.SSHPass, cfg.SudoPass)
	if err != nil {
		cli.FatalExit(cli.Red("   ✗ " + err.Error()))
	}
	defer remote.Close()
	fmt.Println(cli.Green("   ✓ Done"))

	// 1. Check binary
	fmt.Print("\n▶  " + cli.Bold("Checking Sonic binary") + "\n")
	binOut, err := remote.RunWithOutput(`test -f /usr/local/bin/sonic && echo yes || echo no`, "")
	if err != nil {
		fmt.Println(cli.Red("   ✗ Could not check binary: " + err.Error()))
		return
	}
	if strings.TrimSpace(binOut) != "yes" {
		fmt.Println(cli.Red("   ✗ /usr/local/bin/sonic not found"))
		fmt.Println(cli.Yellow("     Trigger the Sonic install workflow from GitHub Actions in your backend fork."))
		fmt.Println()
		return
	}
	fmt.Println(cli.Green("   ✓ /usr/local/bin/sonic found"))

	// 2. Check service file
	fmt.Print("\n▶  " + cli.Bold("Checking Sonic service file") + "\n")
	svcOut, err := remote.RunWithOutput(`test -f /etc/systemd/system/sonic.service && echo yes || echo no`, "")
	if err != nil {
		fmt.Println(cli.Red("   ✗ Could not check service file: " + err.Error()))
		return
	}
	if strings.TrimSpace(svcOut) != "yes" {
		fmt.Println(cli.Yellow("   ⚠  /etc/systemd/system/sonic.service not found"))
		if cli.Confirm("   Create and start the service now?") {
			if err := remote.WriteFile(pipelines.SonicService, "/etc/systemd/system/sonic.service"); err != nil {
				fmt.Println(cli.Red("   ✗ Could not write service file: " + err.Error()))
				return
			}
			if err := remote.Run(`systemctl daemon-reload && systemctl enable sonic && systemctl start sonic`); err != nil {
				fmt.Println(cli.Red("   ✗ Could not start service: " + err.Error()))
				return
			}
			fmt.Println(cli.Green("   ✓ Service created and started"))
		} else {
			fmt.Println(cli.Yellow("   Skipped. Sonic will not run without a service file."))
			fmt.Println()
			return
		}
	} else {
		fmt.Println(cli.Green("   ✓ Service file found"))
	}

	// 3. Check status
	fmt.Print("\n▶  " + cli.Bold("Checking Sonic service status") + "\n")
	status := sonicStatus(remote)
	fmt.Printf("   Status: %s\n", sonicStatusColored(status))

	if status == "active" {
		fmt.Println(cli.Green("   ✓ Sonic is running"))
		fmt.Println()
		return
	}

	// 4. Not active — show logs, offer restart
	fmt.Println()
	fmt.Println(cli.Bold("   Last 50 log lines:"))
	printSonicLogs(remote)
	fmt.Println()

	if !cli.Confirm("   Restart Sonic?") {
		fmt.Println()
		return
	}

	if err := remote.Run(`systemctl restart sonic`); err != nil {
		fmt.Println(cli.Red("   ✗ Restart failed: " + err.Error()))
		fmt.Println()
		return
	}

	// 5. Check status again after restart
	status = sonicStatus(remote)
	fmt.Printf("   Status: %s\n", sonicStatusColored(status))

	if status == "active" {
		fmt.Println(cli.Green("   ✓ Sonic is now running"))
		fmt.Println()
		return
	}

	// Still not active — show logs and tell user to intervene
	fmt.Println()
	fmt.Println(cli.Bold("   Last 50 log lines:"))
	printSonicLogs(remote)
	fmt.Println()
	fmt.Println(cli.Red("   ✗ Sonic is still not running. Manual intervention required."))
	fmt.Println(cli.Yellow("     Connect to your server and investigate with: journalctl -u sonic -n 100"))
	fmt.Println()
}

func sonicStatus(remote *server.Remote) string {
	out, err := remote.RunWithOutput(`systemctl is-active sonic 2>/dev/null || true`, "")
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(out)
}

func sonicStatusColored(status string) string {
	switch status {
	case "active":
		return cli.Green(status)
	case "inactive", "failed":
		return cli.Red(status)
	default:
		return cli.Yellow(status)
	}
}

func printSonicLogs(remote *server.Remote) {
	logs, err := remote.RunWithOutput(`journalctl -u sonic -n 50 --no-pager 2>/dev/null || echo "(no logs available)"`, "")
	if err != nil || strings.TrimSpace(logs) == "" {
		fmt.Println(cli.Yellow("   (could not fetch logs)"))
		return
	}
	for _, line := range strings.Split(strings.TrimSpace(logs), "\n") {
		fmt.Println("   " + line)
	}
}
