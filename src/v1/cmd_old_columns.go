package main

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
	"github.com/kate-makarova/cuento-cli/pkg/schema"
)

// ─── REMOVE OLD COLUMNS ───────────────────────────────────────────────────────
//
// The update migration only adds and changes columns, so a column removed from
// default_tables.sql stays in every migrated forum. This command finds those
// leftovers and drops the ones Cuento's own history shows were removed upstream.

// Origins of a column that is in the live database but not in the schema file.
const (
	originUnknown  = "unknown"  // never in the upstream schema: added by hand, keep it
	originDropped  = "dropped"  // removed from the upstream schema: safe to drop
	originUpstream = "upstream" // in the newest upstream schema: the fork is behind
)

type oldColumn struct {
	table     string
	column    string
	origin    string
	droppedIn gh.Commit // the commit that removed it, when origin is originDropped
	filled    int       // rows with a value in it, counted before dropping
}

// oldColumns lists the live columns that the schema file does not have.
// compareSchemas already leaves out the dynamic _flattened tables.
func oldColumns(reports []tableReport) []oldColumn {
	var cols []oldColumn
	for _, r := range reports {
		if r.status != tableDifferences {
			continue
		}
		for _, c := range r.changes {
			if c.newDef == "" {
				cols = append(cols, oldColumn{table: r.name, column: c.name, origin: originUnknown})
			}
		}
	}
	sort.Slice(cols, func(i, j int) bool {
		if cols[i].table != cols[j].table {
			return cols[i].table < cols[j].table
		}
		return cols[i].column < cols[j].column
	})
	return cols
}

// classifyOldColumns walks the schema file's history newest first and sets the
// origin of each column. The first version that has a column is the last one
// before it was removed, so the commit read just before it is the one that
// removed it. Reading stops once every column is accounted for.
func classifyOldColumns(cols []oldColumn, history []gh.Commit, read func(sha string) (string, error)) error {
	remaining := len(cols)
	for i, commit := range history {
		if remaining == 0 {
			return nil
		}
		sql, err := read(commit.SHA)
		if err != nil {
			return fmt.Errorf("reading the schema at %s: %w", commit.SHA, err)
		}
		tables := schema.ParseTables(sql)
		for j := range cols {
			if cols[j].origin != originUnknown {
				continue
			}
			if _, ok := tables[cols[j].table][cols[j].column]; !ok {
				continue
			}
			remaining--
			if i == 0 {
				cols[j].origin = originUpstream
			} else {
				cols[j].origin = originDropped
				cols[j].droppedIn = history[i-1]
			}
		}
	}
	return nil
}

func droppableColumns(cols []oldColumn) []oldColumn {
	var out []oldColumn
	for _, c := range cols {
		if c.origin == originDropped {
			out = append(out, c)
		}
	}
	return out
}

// countFilledSQL counts, in one query, the rows that hold a value in each column.
func countFilledSQL(cols []oldColumn) string {
	parts := make([]string, len(cols))
	for i, c := range cols {
		parts[i] = fmt.Sprintf("(SELECT COUNT(*) FROM `%s` WHERE `%s` IS NOT NULL)", c.table, c.column)
	}
	return "SELECT " + strings.Join(parts, ", ") + ";\n"
}

// dropColumnsSQL removes the columns with one ALTER TABLE per table.
func dropColumnsSQL(cols []oldColumn) string {
	byTable := map[string][]string{}
	var tables []string
	for _, c := range cols {
		if _, seen := byTable[c.table]; !seen {
			tables = append(tables, c.table)
		}
		byTable[c.table] = append(byTable[c.table], fmt.Sprintf("DROP COLUMN `%s`", c.column))
	}
	sort.Strings(tables)
	var sb strings.Builder
	for _, t := range tables {
		fmt.Fprintf(&sb, "ALTER TABLE `%s` %s;\n", t, strings.Join(byTable[t], ", "))
	}
	return sb.String()
}

// backupTables lists the tables a backup must cover, once each, sorted.
func backupTables(cols []oldColumn) []string {
	seen := map[string]bool{}
	var tables []string
	for _, c := range cols {
		if !seen[c.table] {
			seen[c.table] = true
			tables = append(tables, c.table)
		}
	}
	sort.Strings(tables)
	return tables
}

// runOldColumns finds and reports old columns; apply decides, after the report,
// whether to back up the affected tables and drop the columns.
func runOldColumns(projectName string, saved *ProjectConfig, apply func() bool) {
	s := collectDiagnostics(projectName, saved)
	defer s.remote.Close()

	cols := oldColumns(s.reports)
	if len(cols) == 0 {
		fmt.Println(cli.Green("\n  ✓ No old columns: the database has only the columns of the schema file."))
		return
	}

	fmt.Fprint(os.Stderr, "\n▶  "+cli.Bold("Searching the schema history")+"\n")
	history, err := gh.FileCommits(upstreamBackend, sqlFile, trackBranch)
	if err != nil {
		cli.FatalExit(cli.Red("   ✗ " + err.Error()))
	}
	read := func(sha string) (string, error) {
		fmt.Fprint(os.Stderr, ".")
		return gh.ReadFile(upstreamBackend, sqlFile, sha)
	}
	if err := classifyOldColumns(cols, history, read); err != nil {
		cli.FatalExit(cli.Red("\n   ✗ " + err.Error()))
	}
	fmt.Fprintln(os.Stderr, cli.Green("\n   ✓ Done"))

	if err := countFilled(s, cols); err != nil {
		cli.FatalExit(cli.Red("   ✗ counting values: " + err.Error()))
	}
	droppable := droppableColumns(cols)
	printOldColumns(cols, droppable)

	if len(droppable) == 0 || !apply() {
		return
	}
	backup, err := backupOldColumnTables(s, droppable)
	if err != nil {
		cli.FatalExit(cli.Red("   ✗ backup failed, nothing was dropped: " + err.Error()))
	}
	fmt.Println(cli.Green("   ✓ Backup saved on the server: " + backup))
	if err := s.remote.RunWithInput(s.mysqlCommand(), dropColumnsSQL(droppable)); err != nil {
		cli.FatalExit(cli.Red("   ✗ dropping columns: " + err.Error()))
	}
	fmt.Println(cli.Green(fmt.Sprintf("   ✓ Removed %d old column(s).", len(droppable))))
}

// countFilled sets filled on the columns that are about to be dropped.
func countFilled(s *diagnosticsSession, cols []oldColumn) error {
	var targets []*oldColumn
	for i := range cols {
		if cols[i].origin == originDropped {
			targets = append(targets, &cols[i])
		}
	}
	if len(targets) == 0 {
		return nil
	}
	out, err := s.remote.RunWithOutput(s.mysqlCommand()+" --skip-column-names", countFilledSQL(droppableColumns(cols)))
	if err != nil {
		return err
	}
	return setFilled(targets, out)
}

// setFilled reads the tab-separated counts of countFilledSQL into the columns.
func setFilled(targets []*oldColumn, out string) error {
	fields := strings.Fields(out)
	if len(fields) != len(targets) {
		return fmt.Errorf("unexpected output %q", strings.TrimSpace(out))
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil {
			return fmt.Errorf("unexpected count %q", f)
		}
		targets[i].filled = n
	}
	return nil
}

// backupOldColumnTables dumps the affected tables to a file in the SSH user's
// home directory and returns its path.
func backupOldColumnTables(s *diagnosticsSession, cols []oldColumn) (string, error) {
	file := fmt.Sprintf("cuento-old-columns-%s.sql", time.Now().Format("2006-01-02-1504"))
	script := fmt.Sprintf(`set -e; umask 077; MYSQL_PWD='%s' mysqldump --single-transaction -u %s %s %s > ~/%s; echo ~/%s`,
		s.cfg.DBPass, s.cfg.DBUser, s.cfg.DBName, strings.Join(backupTables(cols), " "), file, file)
	out, err := s.remote.RunWithOutput(script, "")
	return strings.TrimSpace(out), err
}

func printOldColumns(cols, droppable []oldColumn) {
	fmt.Println()
	fmt.Println(cli.Bold(diagnosticsSep))
	fmt.Printf("  %s\n", cli.Bold("Old columns"))
	fmt.Println(cli.Bold(diagnosticsSep))
	for _, c := range cols {
		name := c.table + "." + c.column
		switch c.origin {
		case originDropped:
			fmt.Printf("  %s %s — removed from Cuento in %s (%s), %d row(s) hold a value\n",
				cli.Red("-"), cli.Bold(name), c.droppedIn.SHA[:7], c.droppedIn.Date[:10], c.filled)
		case originUpstream:
			fmt.Printf("  %s %s — in the newest Cuento schema; run Update first, kept\n", cli.Yellow("!"), cli.Bold(name))
		default:
			fmt.Printf("  %s %s — never part of Cuento's schema, kept\n", cli.Yellow("?"), cli.Bold(name))
		}
	}
	fmt.Println()
	if len(droppable) > 0 {
		fmt.Println("  SQL:")
		for _, line := range strings.Split(strings.TrimSpace(dropColumnsSQL(droppable)), "\n") {
			fmt.Println("    " + line)
		}
		fmt.Println()
	}
}

func confirmDropColumns() bool {
	return cli.Confirm("  Back up the affected tables and remove these columns?")
}

// flagDropColumns is the non-interactive rule: drop only with --apply.
func flagDropColumns(applyFlag bool) func() bool {
	return func() bool {
		if !applyFlag {
			fmt.Println("  Report only: rerun with --apply to remove the columns marked -.")
		}
		return applyFlag
	}
}
