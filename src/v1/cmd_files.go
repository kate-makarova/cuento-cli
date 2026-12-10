package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── DOWNLOAD FILES ───────────────────────────────────────────────────────────
//
// Saves the forum's uploaded files (styles, favicon, assets, reactions,
// avatars) as a .tar.gz on this computer, laid out the way the platform's
// forum import expects. Files that ship with the frontend build stay out.

const backendUnitPath = "/etc/systemd/system/cuento-backend.service"

// filesLayout is where the backend keeps uploaded files.
type filesLayout struct {
	publicDir string
	avatarDir string
}

// filesLayoutFromUnit reads PUBLIC_DIR and LOCAL_IMAGE_DIR from the backend's
// systemd unit and applies the backend's own defaults: PUBLIC_DIR is
// ../frontend and avatars live in <public dir>/avatars. Relative paths are
// resolved against the unit's WorkingDirectory, as the backend sees them.
func filesLayoutFromUnit(unit string) filesLayout {
	workDir := "/"
	env := map[string]string{}
	for _, line := range strings.Split(unit, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "WorkingDirectory="); ok {
			workDir = strings.TrimSpace(v)
			continue
		}
		v, ok := strings.CutPrefix(line, "Environment=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		if key, val, ok := strings.Cut(v, "="); ok {
			env[key] = val
		}
	}

	resolve := func(p string) string {
		if !path.IsAbs(p) {
			p = path.Join(workDir, p)
		}
		return path.Clean(p)
	}
	l := filesLayout{publicDir: resolve("../frontend")}
	if p := env["PUBLIC_DIR"]; p != "" {
		l.publicDir = resolve(p)
	}
	l.avatarDir = path.Join(l.publicDir, "avatars")
	if p := env["LOCAL_IMAGE_DIR"]; p != "" {
		l.avatarDir = resolve(p)
	}
	return l
}

// shellQuote wraps s in single quotes for a POSIX shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// downloadFilesScript writes a gzipped tar of the uploaded files to standard
// output. Missing items are skipped; avatars kept outside the public folder
// are stored under avatars/ all the same.
func downloadFilesScript(l filesLayout) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "set -e\ncd %s\nset --\n", shellQuote(l.publicDir))
	sb.WriteString("for f in main_style*.css custom_style*.css favicon.ico assets reactions; do\n" +
		"  if [ -e \"$f\" ]; then set -- \"$@\" \"$f\"; fi\ndone\n")

	if l.avatarDir == path.Join(l.publicDir, "avatars") {
		sb.WriteString("if [ -d avatars ]; then set -- \"$@\" avatars; fi\n")
	} else {
		// --transform applies to every member, so the avatars are added by
		// their full path from / and only that path is renamed.
		rel := strings.TrimPrefix(l.avatarDir, "/")
		fmt.Fprintf(&sb, "if [ -d %s ]; then set -- \"$@\" -C / %s --transform %s; fi\n",
			shellQuote(l.avatarDir), shellQuote(rel),
			shellQuote(fmt.Sprintf(`s,^%s\(/\|$\),avatars\1,`, sedEscape(rel))))
	}
	sb.WriteString("if [ $# -eq 0 ]; then echo \"no uploaded files found in $PWD\" >&2; exit 1; fi\n")
	sb.WriteString("exec tar czf - \"$@\"\n")
	return sb.String()
}

// sedEscape escapes the characters a sed regular expression or the ","
// delimiter would read specially.
func sedEscape(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`\.*[]^$,`, r) {
			sb.WriteByte('\\')
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

// archiveSummary counts what a files archive holds.
type archiveSummary struct {
	files    int
	bytes    int64
	byFolder map[string]int // top-level folder, or "." for top-level files
}

// summarizeArchive reads a .tar.gz to the end, which also proves it is complete.
func summarizeArchive(r io.Reader) (archiveSummary, error) {
	s := archiveSummary{byFolder: map[string]int{}}
	gz, err := gzip.NewReader(r)
	if err != nil {
		return s, fmt.Errorf("not a gzip archive: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return s, nil
		}
		if err != nil {
			return s, fmt.Errorf("reading the archive: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		n, err := io.Copy(io.Discard, tr)
		if err != nil {
			return s, fmt.Errorf("reading %s: %w", h.Name, err)
		}
		folder := "."
		if top, _, ok := strings.Cut(strings.TrimPrefix(h.Name, "./"), "/"); ok {
			folder = top
		}
		s.files++
		s.bytes += n
		s.byFolder[folder]++
	}
}

func (s archiveSummary) print() {
	fmt.Printf("   %d files, %.1f MB\n", s.files, float64(s.bytes)/(1<<20))
	folders := make([]string, 0, len(s.byFolder))
	for f := range s.byFolder {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	for _, f := range folders {
		label := f + "/"
		if f == "." {
			label = "top level"
		}
		fmt.Printf("     %-12s %d\n", label, s.byFolder[f])
	}
}

// filesArchiveName is the default local file name for a project's archive.
func filesArchiveName(projectName string, now time.Time) string {
	return fmt.Sprintf("%s-files-%s.tar.gz", projectName, now.Format("2006-01-02-15-04-05"))
}

func runDownloadFiles(projectName string, saved *ProjectConfig, output string) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}
	if output == "" {
		output = filesArchiveName(projectName, time.Now())
	}
	partial := output + ".partial"

	var remote *server.Remote
	var layout filesLayout
	var summary archiveSummary
	defer func() {
		if remote != nil {
			remote.Close()
		}
	}()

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
			Name: "Find the files folders",
			Fn: func() error {
				unit, err := remote.RunWithOutput("cat "+backendUnitPath, "")
				if err != nil {
					return fmt.Errorf("reading %s: %w", backendUnitPath, err)
				}
				layout = filesLayoutFromUnit(unit)
				fmt.Printf("   public: %s\n   avatars: %s\n", layout.publicDir, layout.avatarDir)
				return nil
			},
		},
		{
			Name: "Download the archive",
			Fn: func() error {
				return downloadArchive(remote, downloadFilesScript(layout), partial)
			},
		},
		{
			Name: "Check the archive",
			Fn: func() error {
				var err error
				summary, err = summarizeFile(partial)
				if err != nil {
					os.Remove(partial)
					return err
				}
				return os.Rename(partial, output)
			},
		},
	}, 0, nil)

	abs, _ := filepath.Abs(output)
	fmt.Println(cli.Green("   ✓ Saved to " + abs))
	summary.print()
	fmt.Println()
}

// downloadArchive streams the script's output into a new file at dest,
// removing the file if anything goes wrong.
func downloadArchive(remote *server.Remote, script, dest string) error {
	f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	err = remote.RunToWriter(script, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dest)
	}
	return err
}

func summarizeFile(name string) (archiveSummary, error) {
	f, err := os.Open(name)
	if err != nil {
		return archiveSummary{}, err
	}
	defer f.Close()
	return summarizeArchive(f)
}
