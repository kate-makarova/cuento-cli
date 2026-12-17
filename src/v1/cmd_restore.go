package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── RESTORE ──────────────────────────────────────────────────────────────────
//
// Loads a database dump and/or a forum files archive into a self-hosted forum:
// a backup of this forum, or a forum moved from the Cuento platform. Both are
// checked on this computer first with the rules the platform's forum import
// uses (cuento-backend-multitenant src/Platform/import.go, import_files.go);
// keep the two in step.

// restoreInputs are the local files to restore; either may be empty.
type restoreInputs struct {
	dump  string
	files string
}

// ── Database dump ──

var (
	// definerClause matches DEFINER=`user`@`host`, in a versioned comment or not.
	// A platform dump names its f<id> user, which does not exist here.
	definerClause = regexp.MustCompile("(/\\*!\\d+ )?DEFINER=(`[^`]*`|'[^']*'|[^@\\s]+)@(`[^`]*`|'[^']*'|[^\\s*]+)\\s*(\\*/ ?)?")
	// databaseLine matches statements that create or switch databases: the dump
	// always goes into the project's own database.
	databaseLine = regexp.MustCompile(`(?i)^\s*(CREATE\s+DATABASE\b|USE\s)`)
	// clientCommand matches mysql client commands that reach outside the database.
	clientCommand = regexp.MustCompile(`(?i)^\s*(\\[!.TPrCu]|(system|source|tee|pager|connect)(\s|;|$))`)
	createTable   = regexp.MustCompile("^CREATE TABLE `([^`]+)`")
)

// filterDumpLine returns line as it is loaded. Rows are never changed.
func filterDumpLine(line []byte) ([]byte, error) {
	if bytes.HasPrefix(line, []byte("INSERT INTO")) {
		return line, nil
	}
	if clientCommand.Match(line) {
		return nil, fmt.Errorf("mysql client commands are not allowed: %.40q", line)
	}
	if databaseLine.Match(line) {
		return nil, nil
	}
	if bytes.Contains(line, []byte("DEFINER=")) {
		line = definerClause.ReplaceAll(line, nil)
	}
	return line, nil
}

// dumpSummary describes a checked dump.
type dumpSummary struct {
	tables   int
	definers int // lines whose DEFINER clause was removed
}

func (s dumpSummary) print() {
	fmt.Printf("   %d tables", s.tables)
	if s.definers > 0 {
		fmt.Printf(", DEFINER removed from %d lines", s.definers)
	}
	fmt.Println()
}

// maybeGunzip reads gzip when r starts with the gzip magic, plain text otherwise.
func maybeGunzip(r io.Reader) (io.Reader, error) {
	br := bufio.NewReader(r)
	magic, err := br.Peek(2)
	if err != nil || !bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		return br, nil
	}
	return gzip.NewReader(br)
}

// filterDump copies the dump in src (plain or gzip) to dst through filterDumpLine.
// It refuses a dump without the global_settings table, which every Cuento
// database has: anything else is the wrong file.
func filterDump(src io.Reader, dst io.Writer) (dumpSummary, error) {
	var s dumpSummary
	in, err := maybeGunzip(src)
	if err != nil {
		return s, fmt.Errorf("not a valid gzip file: %w", err)
	}
	r := bufio.NewReaderSize(in, 1<<20)
	w := bufio.NewWriterSize(dst, 1<<20)
	cuento := false
	for lineNo := 1; ; lineNo++ {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			out, ferr := filterDumpLine(line)
			if ferr != nil {
				return s, fmt.Errorf("line %d: %w", lineNo, ferr)
			}
			if m := createTable.FindSubmatch(line); m != nil {
				s.tables++
				cuento = cuento || string(m[1]) == "global_settings"
			}
			if len(out) != len(line) && out != nil {
				s.definers++
			}
			if _, werr := w.Write(out); werr != nil {
				return s, werr
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return s, fmt.Errorf("reading the dump: %w", err)
		}
	}
	if !cuento {
		return s, errors.New("this is not a Cuento database dump: it has no global_settings table")
	}
	return s, w.Flush()
}

// gzipFilteredDump streams the filtered dump at name as gzip into w.
func gzipFilteredDump(name string, w io.Writer) (dumpSummary, error) {
	f, err := os.Open(name)
	if err != nil {
		return dumpSummary{}, err
	}
	defer f.Close()
	gz := gzip.NewWriter(w)
	s, err := filterDump(f, gz)
	if err != nil {
		return s, err
	}
	return s, gz.Close()
}

// ── Files archive ──

var (
	forumSubdirs   = []string{"assets", "avatars", "reactions"}
	stylesheetName = regexp.MustCompile(`^(main_style|custom_style)[A-Za-z0-9_.-]*\.css$`)
)

// forumArchiveEntry checks one entry of a forum files archive and returns its
// clean name; keep is false for entries skipped silently (macOS metadata).
func forumArchiveEntry(h *tar.Header) (name string, keep bool, err error) {
	name = strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
	base := path.Base(name)
	if name == "" || name == "." || strings.HasPrefix(base, "._") || base == ".DS_Store" {
		return "", false, nil
	}
	if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
		return "", false, fmt.Errorf("%s: only files and directories are allowed", h.Name)
	}
	if path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return "", false, fmt.Errorf("%s: the path leaves the forum's folder", h.Name)
	}
	top, _, nested := strings.Cut(name, "/")
	switch {
	case slices.Contains(forumSubdirs, top) && (nested || h.Typeflag == tar.TypeDir):
		return name, true, nil
	case !nested && h.Typeflag == tar.TypeReg && (name == "favicon.ico" || stylesheetName.MatchString(name)):
		return name, true, nil
	}
	return "", false, fmt.Errorf("%s is not a forum file (stylesheets, favicon.ico, assets/, reactions/, avatars/)", h.Name)
}

// checkFilesArchive reads the whole archive, which proves it is complete, and
// checks every entry.
func checkFilesArchive(r io.Reader) (archiveSummary, error) {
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
			if s.files == 0 {
				return s, errors.New("the archive has no forum files")
			}
			return s, nil
		}
		if err != nil {
			return s, fmt.Errorf("reading the archive: %w", err)
		}
		name, keep, err := forumArchiveEntry(h)
		if err != nil {
			return s, err
		}
		if !keep || h.Typeflag != tar.TypeReg {
			continue
		}
		n, err := io.Copy(io.Discard, tr)
		if err != nil {
			return s, fmt.Errorf("reading %s: %w", h.Name, err)
		}
		folder := "."
		if top, _, ok := strings.Cut(name, "/"); ok {
			folder = top
		}
		s.files++
		s.bytes += n
		s.byFolder[folder]++
	}
}

func checkFilesArchiveFile(name string) (archiveSummary, error) {
	f, err := os.Open(name)
	if err != nil {
		return archiveSummary{}, err
	}
	defer f.Close()
	return checkFilesArchive(f)
}

// ── Server side ──

// restorePlan is everything the server-side script needs.
type restorePlan struct {
	dir      string // private temp folder holding the uploads
	hasDump  bool
	hasFiles bool
	layout   filesLayout
	dbUser   string
	dbPass   string
	dbName   string
	domain   string
}

var domainName = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

// restoreScript stops the backend, loads the uploads and always starts the
// backend again and removes the uploads, also when a step fails.
func restoreScript(p restorePlan) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "set -eu -o pipefail\ndir=%s\n", server.ShellQuote(p.dir))
	sb.WriteString(`finish() {
  status=$?
  rm -rf "$dir"
  sudo systemctl start cuento-backend || { echo "cuento-backend did not start" >&2; status=1; }
  exit $status
}
trap finish EXIT
`)
	// Check the uploads arrived whole before the forum goes offline.
	if p.hasDump {
		sb.WriteString("gunzip -t \"$dir/dump.sql.gz\"\n")
	}
	if p.hasFiles {
		sb.WriteString("tar tzf \"$dir/files.tar.gz\" > /dev/null\n")
	}
	sb.WriteString("sudo systemctl stop cuento-backend\n")
	if p.hasDump {
		fmt.Fprintf(&sb, "db() { MYSQL_PWD=%s mysql -u %s %s \"$@\"; }\n",
			server.ShellQuote(p.dbPass), server.ShellQuote(p.dbUser), server.ShellQuote(p.dbName))
		sb.WriteString(`echo "Loading the database..."
gunzip -c "$dir/dump.sql.gz" | db
db -e "DELETE FROM sonic_ingest_cursor; DELETE FROM qdrant_ingest_cursor;"
`)
		if domainName.MatchString(p.domain) {
			fmt.Fprintf(&sb, "db -e \"UPDATE global_settings SET setting_value = '%s' WHERE setting_name = 'domain';\"\n", p.domain)
		}
		// Tables added later by update take the database default: it must be the
		// collation the restored tables use, or text comparisons between them fail.
		sb.WriteString(`collation=$(db -N -e "SELECT table_collation FROM information_schema.tables WHERE table_schema = DATABASE() AND table_type = 'BASE TABLE' GROUP BY table_collation ORDER BY COUNT(*) DESC, table_collation LIMIT 1")
case "$collation" in
  ''|*[!a-z0-9_]*) echo "Keeping the database collation" ;;
  *) db -e "ALTER DATABASE COLLATE $collation" ;;
esac
`)
	}
	if p.hasFiles {
		fmt.Fprintf(&sb, "public=%s\navatars=%s\n", server.ShellQuote(p.layout.publicDir), server.ShellQuote(p.layout.avatarDir))
		sb.WriteString(`echo "Copying the files..."
mkdir "$dir/files"
tar xzf "$dir/files.tar.gz" -C "$dir/files" --no-same-owner --no-same-permissions --exclude='._*' --exclude=.DS_Store
mkdir -p "$public" "$avatars"
find "$dir/files" -mindepth 1 -maxdepth 1 -type f -exec cp {} "$public/" \;
for sub in assets reactions; do
  if [ -d "$dir/files/$sub" ]; then mkdir -p "$public/$sub" && cp -R "$dir/files/$sub/." "$public/$sub/"; fi
done
if [ -d "$dir/files/avatars" ]; then cp -R "$dir/files/avatars/." "$avatars/"; fi
sudo chown -R www-data:www-data "$public" "$avatars"
`)
	}
	return sb.String()
}

// ── Command ──

// promptRestoreInputs asks for the local files; ok is false when neither is given.
func promptRestoreInputs() (restoreInputs, bool) {
	in := restoreInputs{
		dump:  cleanLocalPath(cli.PromptDefault("Database dump (.sql or .sql.gz), empty to skip", "")),
		files: cleanLocalPath(cli.PromptDefault("Forum files archive (.tar.gz), empty to skip", "")),
	}
	if in.dump == "" && in.files == "" {
		fmt.Println(cli.Yellow("  Nothing to restore."))
		return in, false
	}
	return in, true
}

// cleanLocalPath undoes what pasting or dragging a file into a terminal adds:
// surrounding quotes, backslash-escaped spaces and a leading ~/.
func cleanLocalPath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
		p = p[1 : len(p)-1]
	}
	p = strings.ReplaceAll(p, `\ `, " ")
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			p = home + "/" + rest
		}
	}
	return p
}

// confirmRestore asks before anything on the server changes.
func confirmRestore() bool {
	return cli.Confirm("  Stop the forum and restore these into it?")
}

// flagRestore is the non-interactive rule: restore only with --apply.
func flagRestore(applyFlag bool) func() bool {
	return func() bool {
		if !applyFlag {
			fmt.Println("  Check only: rerun with --apply to restore.")
		}
		return applyFlag
	}
}

func runRestore(projectName string, saved *ProjectConfig, in restoreInputs, apply func() bool) {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}
	var remote *server.Remote
	var plan restorePlan
	defer func() {
		if remote != nil {
			remote.Close()
		}
	}()

	var checks []cli.Step
	if in.dump != "" {
		checks = append(checks, cli.Step{Name: "Check the database dump", Fn: func() error {
			s, err := gzipFilteredDump(in.dump, io.Discard)
			if err == nil {
				s.print()
			}
			return err
		}})
	}
	if in.files != "" {
		checks = append(checks, cli.Step{Name: "Check the files archive", Fn: func() error {
			s, err := checkFilesArchiveFile(in.files)
			if err == nil {
				s.print()
			}
			return err
		}})
	}
	checks = append(checks,
		cli.Step{Name: "Connect to server", Fn: func() error {
			var err error
			remote, err = server.Connect(saved.ServerIP, saved.SSHUser, saved.SSHPass, saved.SudoPass)
			return err
		}},
		cli.Step{Name: "Find the files folders", Fn: func() error {
			unit, err := remote.RunWithOutput("cat "+backendUnitPath, "")
			if err != nil {
				return fmt.Errorf("reading %s: %w", backendUnitPath, err)
			}
			plan.layout = filesLayoutFromUnit(unit)
			fmt.Printf("   public: %s\n   avatars: %s\n", plan.layout.publicDir, plan.layout.avatarDir)
			return nil
		}},
	)
	cli.RunSteps(checks, 0, nil)

	describeRestore(saved, in, plan.layout)
	if !apply() {
		return
	}

	plan.hasDump, plan.hasFiles = in.dump != "", in.files != ""
	plan.dbUser, plan.dbPass, plan.dbName, plan.domain = saved.DBUser, saved.DBPass, saved.DBName, saved.Domain
	cli.RunSteps([]cli.Step{
		{Name: "Upload", Fn: func() error {
			dir, err := remote.RunWithOutput("mktemp -d /tmp/cuento-restore.XXXXXX", "")
			if err != nil {
				return fmt.Errorf("creating a temporary folder: %w", err)
			}
			plan.dir = strings.TrimSpace(dir)
			if err := uploadInputs(remote, plan.dir, in); err != nil {
				_ = remote.Run("rm -rf " + server.ShellQuote(plan.dir))
				return err
			}
			return nil
		}},
		{Name: "Restore (the forum is offline meanwhile)", Fn: func() error {
			return remote.Run(restoreScript(plan))
		}},
	}, 0, nil)
	printRestoreNextSteps(in)
}

func describeRestore(saved *ProjectConfig, in restoreInputs, layout filesLayout) {
	fmt.Println(cli.Bold("  This will:"))
	fmt.Println("   - stop cuento-backend on " + saved.ServerIP + " while restoring")
	if in.dump != "" {
		fmt.Printf("   - replace the tables of database %s with those in %s\n", saved.DBName, in.dump)
	}
	if in.files != "" {
		fmt.Printf("   - copy the files of %s into %s, replacing files with the same names\n", in.files, layout.publicDir)
	}
	fmt.Println()
}

// uploadInputs streams the filtered dump and the files archive into dir.
func uploadInputs(remote *server.Remote, dir string, in restoreInputs) error {
	if in.dump != "" {
		pr, pw := io.Pipe()
		go func() {
			_, err := gzipFilteredDump(in.dump, pw)
			pw.CloseWithError(err)
		}()
		err := remote.Upload(pr, dir+"/dump.sql.gz")
		pr.CloseWithError(err) // stops the filter if the upload failed first
		if err != nil {
			return fmt.Errorf("uploading the dump: %w", err)
		}
	}
	if in.files != "" {
		f, err := os.Open(in.files)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := remote.Upload(f, dir+"/files.tar.gz"); err != nil {
			return fmt.Errorf("uploading the files archive: %w", err)
		}
	}
	return nil
}

func printRestoreNextSteps(in restoreInputs) {
	fmt.Println(cli.Green("  ✓ Restored. The forum is running again."))
	fmt.Println()
	fmt.Println(cli.Bold("  Next:"))
	if in.dump != "" {
		fmt.Println("   - If the dump comes from an older Cuento version, run Update and apply the migration.")
		fmt.Println("   - Run Set superuser: user ids come from the dump.")
		fmt.Println("   - Rebuild search in Admin → Search; the search indexes start empty.")
		fmt.Println("   - Everyone has to log in again.")
	}
	fmt.Println()
}
