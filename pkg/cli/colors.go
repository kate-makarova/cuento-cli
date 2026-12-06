package cli

import (
	"os"
	"runtime"

	"golang.org/x/term"
)

// ─── ANSI colours ─────────────────────────────────────────────────────────────

const (
	colorReset  = "\033[0m"
	colorRed    = "\033[31m"
	colorGreen  = "\033[32m"
	colorYellow = "\033[33m"
	colorBlue   = "\033[34m"
	colorCyan   = "\033[36m"
	colorBold   = "\033[1m"
)

// colorsEnabled is set at startup based on whether the terminal supports ANSI.
// Windows CMD and PowerShell on versions before Windows 10 do not support ANSI
// escape codes and will render them as raw text. Output that is not a terminal
// (pipes, logs, AI agents) and NO_COLOR (https://no-color.org) get plain text.
var colorsEnabled = runtime.GOOS != "windows" &&
	term.IsTerminal(int(os.Stdout.Fd())) &&
	os.Getenv("NO_COLOR") == ""

func Bold(s string) string {
	if colorsEnabled {
		return colorBold + s + colorReset
	}
	return s
}
func Green(s string) string {
	if colorsEnabled {
		return colorGreen + s + colorReset
	}
	return s
}
func Red(s string) string {
	if colorsEnabled {
		return colorRed + s + colorReset
	}
	return s
}
func Yellow(s string) string {
	if colorsEnabled {
		return colorYellow + s + colorReset
	}
	return s
}
func Blue(s string) string {
	if colorsEnabled {
		return colorBlue + s + colorReset
	}
	return s
}
func Cyan(s string) string {
	if colorsEnabled {
		return colorCyan + s + colorReset
	}
	return s
}
