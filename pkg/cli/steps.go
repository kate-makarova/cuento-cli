package cli

import (
	"fmt"
	"os"
	"runtime"
)

// ─── Step runner ──────────────────────────────────────────────────────────────

// Step is one named action of a RunSteps sequence.
type Step struct {
	Name   string
	Fn     func() error
	Always bool // run even when skipping (e.g. connect to server)
}

// FatalExit prints an error and exits with status 1. On Windows it pauses so the
// user can read the message before the console window closes, unless the CLI is
// running a command non-interactively.
func FatalExit(msg string) {
	fmt.Println(msg)
	if runtime.GOOS == "windows" && !NonInteractive {
		fmt.Println("\nPress Enter to exit...")
		_, _ = reader.ReadString('\n')
	}
	os.Exit(1)
}

// RunSteps executes steps sequentially. startFrom (1-indexed) skips earlier steps
// unless they are marked always. onStepDone is called with the 1-indexed step number
// after each step completes (use nil when progress tracking is not needed).
func RunSteps(steps []Step, startFrom int, onStepDone func(int)) {
	passed, skipped := 0, 0
	for i, s := range steps {
		stepNum := i + 1
		skip := stepNum < startFrom && !s.Always
		if skip {
			fmt.Printf("\n▶  %s %s\n", s.Name, Cyan("(already done)"))
			skipped++
			continue
		}
		label := s.Name
		if stepNum < startFrom && s.Always {
			label += " (prerequisite)"
		}
		fmt.Printf("\n▶  %s\n", Bold(label))
		if err := s.Fn(); err != nil {
			FatalExit(Red("   ✗ "+err.Error()) + Red("\nStopped."))
		}
		fmt.Println(Green("   ✓ Done"))
		passed++
		if onStepDone != nil && stepNum >= startFrom {
			onStepDone(stepNum)
		}
	}
	fmt.Println()
	fmt.Println(Bold("─────────── Done ───────────"))
	if skipped > 0 {
		fmt.Printf("  %s  %d steps completed, %d skipped\n", Green("✓"), passed, skipped)
	} else {
		fmt.Printf("  %s  %d steps completed\n", Green("✓"), passed)
	}
	fmt.Println("────────────────────────────")
}
