package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"golang.org/x/term"
)

// ─── Prompts ──────────────────────────────────────────────────────────────────

var reader = bufio.NewReader(os.Stdin)

// NonInteractive is set when the CLI runs a command from its arguments. Commands
// must never wait for input, so any prompt reached in that mode is an error.
var NonInteractive bool

var (
	ErrNonInteractive = errors.New("input required, but the CLI is running a command non-interactively")
	ErrInputClosed    = errors.New("input closed before an answer was given")
)

func checkInteractive() error {
	if NonInteractive {
		return ErrNonInteractive
	}
	return nil
}

// readLine returns the next trimmed line. A final line without a newline still
// counts; closed input with nothing left is an error rather than an empty answer,
// so required prompts cannot loop forever.
func readLine() (string, error) {
	if err := checkInteractive(); err != nil {
		return "", err
	}
	line, err := reader.ReadString('\n')
	if err != nil && line == "" {
		return "", ErrInputClosed
	}
	return strings.TrimSpace(line), nil
}

func mustReadLine() string {
	line, err := readLine()
	if err != nil {
		FatalExit(Red("  ✗ " + err.Error()))
	}
	return line
}

func mustBeInteractive() {
	if err := checkInteractive(); err != nil {
		FatalExit(Red("  ✗ " + err.Error()))
	}
}

func PromptDefault(q, def string) string {
	mustBeInteractive()
	fmt.Printf("%s%s [%s]: ", Cyan("? "), q, Yellow(def))
	line := mustReadLine()
	if line == "" {
		return def
	}
	return line
}

func PromptRequired(q string) string {
	mustBeInteractive()
	for {
		fmt.Print(Cyan("? ") + q + ": ")
		line := mustReadLine()
		if line != "" {
			return line
		}
		fmt.Println(Yellow("  This field is required."))
	}
}

func PromptPassword(q string) string {
	mustBeInteractive()
	// term.ReadPassword uses raw console mode which is unreliable on old Windows
	// (8.1 and earlier). Fall back to plain input on Windows; the token is not
	// echoed on Unix-like systems but will be visible on legacy Windows consoles.
	if runtime.GOOS != "windows" && term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print(Cyan("? ") + q + ": ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err == nil {
			return string(b)
		}
	}
	fmt.Print(Cyan("? ") + q + " (input visible): ")
	return mustReadLine()
}

func PromptPasswordDefault(q, saved string) string {
	mustBeInteractive()
	hint := ""
	if saved != "" {
		hint = " [saved, Enter to keep]"
	}
	if runtime.GOOS != "windows" && term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print(Cyan("? ") + q + hint + ": ")
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Println()
		if err == nil {
			if string(b) == "" {
				return saved
			}
			return string(b)
		}
	}
	fmt.Print(Cyan("? ") + q + hint + " (input visible): ")
	val := mustReadLine()
	if val == "" {
		return saved
	}
	return val
}

func Confirm(q string) bool {
	mustBeInteractive()
	fmt.Print(Cyan("? ") + q + " [y/N]: ")
	return strings.EqualFold(mustReadLine(), "y")
}
