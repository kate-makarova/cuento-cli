package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/server"
	"golang.org/x/crypto/ssh"
)

// ─── RECOUNT TOTALS ───────────────────────────────────────────────────────────

// recountTooOldExit is the script's exit status when the backend binary has no recount-totals
// command: an older binary ignores the argument and would start a second server instead.
const recountTooOldExit = 4

// recountTotalsScript runs `cuento-backend recount-totals` with the Environment= lines of the
// backend's systemd unit, from its working directory. It prints the backend's JSON report.
func recountTotalsScript() string {
	return fmt.Sprintf(`unit=/etc/systemd/system/cuento-backend.service
dir=/var/www/backend
bin="$dir/cuento-backend"
if [ ! -x "$bin" ]; then
  echo "backend binary $bin not found" >&2
  exit 3
fi
if ! grep -aq recount-totals "$bin"; then
  echo "this backend version has no recount-totals command" >&2
  exit %d
fi
set --
while IFS= read -r kv; do
  [ -n "$kv" ] && set -- "$@" "$kv"
done <<ENV
$(sed -n 's/^Environment="\(.*\)"$/\1/p' "$unit")
ENV
cd "$dir" && env "$@" "$bin" recount-totals`, recountTooOldExit)
}

type totalChange struct {
	Name string `json:"name"`
	Old  int64  `json:"old"`
	New  int64  `json:"new"`
}

// parseRecountReport reads the backend's {"totals": [...]} report.
func parseRecountReport(out string) ([]totalChange, error) {
	var report struct {
		Totals []totalChange `json:"totals"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &report); err != nil {
		return nil, fmt.Errorf("unexpected output from the backend: %q", strings.TrimSpace(out))
	}
	if len(report.Totals) == 0 {
		return nil, fmt.Errorf("the backend reported no totals")
	}
	return report.Totals, nil
}

var totalLabels = map[string]string{
	"total_user_number":             "Users",
	"total_character_number":        "Characters",
	"total_active_character_number": "Active characters",
	"total_episode_number":          "Scenes",
	"total_topic_number":            "Topics",
	"total_post_number":             "Posts",
	"total_episode_post_number":     "Scene posts",
	"last_user":                     "Newest user (id)",
}

// formatTotals renders one line per total: label, old → new, and "unchanged" when equal.
func formatTotals(changes []totalChange) string {
	var b strings.Builder
	for _, ch := range changes {
		label := totalLabels[ch.Name]
		if label == "" {
			label = ch.Name
		}
		note := ""
		if ch.Old == ch.New {
			note = "  (unchanged)"
		}
		fmt.Fprintf(&b, "  %-20s %8d → %-8d%s\n", label, ch.Old, ch.New, note)
	}
	return b.String()
}

// recountError explains the script's failure, naming an outdated backend clearly.
func recountError(err error) error {
	var exit *ssh.ExitError
	if errors.As(err, &exit) && exit.ExitStatus() == recountTooOldExit {
		return fmt.Errorf("this forum's backend is too old to recount totals: run Update first, then try again")
	}
	return err
}

func runRecountTotals(projectName string, saved *ProjectConfig) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	var remote *server.Remote
	var changes []totalChange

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
			Name: "Recount forum totals",
			Fn: func() error {
				out, err := remote.RunWithOutput(recountTotalsScript(), "")
				if err != nil {
					return recountError(err)
				}
				changes, err = parseRecountReport(out)
				return err
			},
		},
	}, 0, nil)

	if remote != nil {
		remote.Close()
	}

	fmt.Println(cli.Green("  ✓ Totals recounted:"))
	fmt.Print(formatTotals(changes))
	fmt.Println()
}
