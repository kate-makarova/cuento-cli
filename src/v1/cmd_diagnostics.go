package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
	"github.com/kate-makarova/cuento-cli/pkg/gh"
	"github.com/kate-makarova/cuento-cli/pkg/schema"
	"github.com/kate-makarova/cuento-cli/pkg/server"
)

// ─── DATABASE DIAGNOSTICS ─────────────────────────────────────────────────────

type riskLevel int

const (
	riskNone    riskLevel = 0
	riskMinimal riskLevel = 1
	riskLow     riskLevel = 2
	riskMedium  riskLevel = 3
	riskHigh    riskLevel = 4
)

func (r riskLevel) label() string {
	switch r {
	case riskMinimal:
		return "Minimal"
	case riskLow:
		return "Low"
	case riskMedium:
		return "Medium"
	case riskHigh:
		return "High"
	default:
		return "—"
	}
}

func (r riskLevel) colored() string {
	switch r {
	case riskMinimal:
		return cli.Green("Minimal")
	case riskLow:
		return cli.Cyan("Low")
	case riskMedium:
		return cli.Yellow("Medium")
	case riskHigh:
		return cli.Red("High")
	default:
		return "—"
	}
}

var reExtractType = regexp.MustCompile(`(?i)^\w+\s+(\w+)(?:\((\d+))?`)

func extractBaseType(colDef string) (string, int) {
	def := strings.ReplaceAll(strings.TrimSpace(colDef), "`", "")
	m := reExtractType.FindStringSubmatch(def)
	if m == nil {
		return "", 0
	}
	t := strings.ToLower(m[1])
	size := 0
	if len(m) > 2 && m[2] != "" {
		size, _ = strconv.Atoi(m[2])
	}
	return t, size
}

func numericTypeRank(t string) int {
	switch t {
	case "tinyint":
		return 1
	case "smallint":
		return 2
	case "mediumint":
		return 3
	case "int", "integer":
		return 4
	case "bigint":
		return 5
	case "float":
		return 6
	case "double", "real":
		return 7
	}
	return 0
}

func textTypeRank(t string) int {
	switch t {
	case "tinytext":
		return 1
	case "text":
		return 2
	case "mediumtext":
		return 3
	case "longtext":
		return 4
	}
	return 0
}

func isNullableOrHasDefault(colDef string) bool {
	upper := strings.ToUpper(colDef)
	return !strings.Contains(upper, "NOT NULL") || strings.Contains(upper, "DEFAULT")
}

func assessTypeRisk(oldDef, newDef string) (riskLevel, string) {
	oldType, oldSize := extractBaseType(oldDef)
	newType, newSize := extractBaseType(newDef)

	if oldType == newType {
		if oldSize == 0 || newSize == 0 || newSize >= oldSize {
			return riskLow, "column type expanded"
		}
		return riskHigh, "column type shrunk"
	}

	oldNum := numericTypeRank(oldType)
	newNum := numericTypeRank(newType)
	if oldNum > 0 && newNum > 0 {
		if newNum >= oldNum {
			return riskLow, "numeric type expanded"
		}
		return riskHigh, "numeric type shrunk"
	}

	oldText := textTypeRank(oldType)
	newText := textTypeRank(newType)
	if oldText > 0 && newText > 0 {
		if newText >= oldText {
			return riskLow, "text type expanded"
		}
		return riskHigh, "text type shrunk"
	}

	return riskHigh, "data type changed"
}

type colChange struct {
	name   string
	oldDef string // empty = new column
	newDef string // empty = dropped column
	risk   riskLevel
	reason string
}

// fetchLiveSchema uses SHOW CREATE TABLE for each table so the returned
// CREATE statements match what MySQL actually stores, avoiding the formatting
// differences that mysqldump introduces.
func fetchLiveSchema(r *server.Remote, dbUser, dbPass, dbName string) (string, error) {
	tablesOut, err := r.RunWithOutput(
		fmt.Sprintf(`MYSQL_PWD='%s' mysql -u %s %s --skip-column-names -e "SHOW TABLES"`, dbPass, dbUser, dbName),
		"",
	)
	if err != nil {
		return "", err
	}

	var sb strings.Builder
	for _, tableName := range strings.Split(strings.TrimSpace(tablesOut), "\n") {
		tableName = strings.TrimSpace(tableName)
		if tableName == "" {
			continue
		}
		createOut, err := r.RunWithOutput(
			fmt.Sprintf("MYSQL_PWD='%s' mysql -u %s %s --skip-column-names -e 'SHOW CREATE TABLE %s'", dbPass, dbUser, dbName, tableName),
			"",
		)
		if err != nil {
			return "", fmt.Errorf("SHOW CREATE TABLE %s: %w", tableName, err)
		}
		// Output is two tab-separated columns: tablename\tCREATE TABLE ...
		// MySQL batch mode escapes newlines as \n and tabs as \t within values.
		parts := strings.SplitN(createOut, "\t", 2)
		if len(parts) == 2 {
			stmt := parts[1]
			stmt = strings.ReplaceAll(stmt, `\n`, "\n")
			stmt = strings.ReplaceAll(stmt, `\t`, "\t")
			stmt = strings.TrimSpace(stmt)
			if !strings.HasSuffix(stmt, ";") {
				stmt += ";"
			}
			sb.WriteString(stmt)
			sb.WriteString("\n\n")
		}
	}
	return sb.String(), nil
}

func queryRowCount(r *server.Remote, dbUser, dbPass, dbName, tableName string) (int, error) {
	out, err := r.RunWithOutput(
		fmt.Sprintf(`MYSQL_PWD='%s' mysql -u %s %s --skip-column-names`, dbPass, dbUser, dbName),
		fmt.Sprintf("SELECT COUNT(*) FROM `%s`;\n", tableName),
	)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0, fmt.Errorf("unexpected row count output: %q", strings.TrimSpace(out))
	}
	return n, nil
}

// Table statuses in a diagnostics report.
const (
	tableOK          = "ok"
	tableMissing     = "missing"     // in the schema file, not in the database
	tableDifferences = "differences" // columns differ
	tableExtra       = "extra"       // in the database, not in the schema file
)

type tableReport struct {
	name      string
	status    string
	schemaSQL string // CREATE statement from the schema file
	liveSQL   string // CREATE statement from the live database
	changes   []colChange
	risk      riskLevel
	alters    []string // ALTER statements that bring the live table in line
	rowCount  int
	rowErr    error // set when the row count could not be read
}

// compareSchemas diffs the schema file against the live database. Tables from the
// schema file come first, sorted by name, followed by extra live tables.
func compareSchemas(sqlSchema, liveSchema string) []tableReport {
	sqlTables := schema.ParseTables(sqlSchema)
	liveTables := schema.ParseTables(liveSchema)

	var reports []tableReport
	for _, tableName := range sortedKeys(sqlTables) {
		r := tableReport{
			name:      tableName,
			schemaSQL: schema.CreateTableSQL(sqlSchema, tableName),
			liveSQL:   schema.CreateTableSQL(liveSchema, tableName),
		}
		liveCols, exists := liveTables[tableName]
		switch {
		case !exists:
			r.status = tableMissing
		default:
			r.changes = columnChanges(tableName, sqlTables[tableName], liveCols)
			r.status = tableOK
			if len(r.changes) > 0 {
				r.status = tableDifferences
				r.risk, r.alters = planAlters(tableName, r.changes)
			}
		}
		reports = append(reports, r)
	}
	for _, tableName := range sortedKeys(liveTables) {
		if _, inSQL := sqlTables[tableName]; !inSQL {
			reports = append(reports, tableReport{name: tableName, status: tableExtra})
		}
	}
	return reports
}

func sortedKeys(m map[string]map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func columnChanges(tableName string, sqlCols, liveCols map[string]string) []colChange {
	var changes []colChange
	for colName, newDef := range sqlCols {
		oldDef, known := liveCols[colName]
		if !known {
			risk, reason := riskLow, "new nullable column"
			if !isNullableOrHasDefault(newDef) {
				risk, reason = riskMedium, "new NOT NULL column without default"
			}
			changes = append(changes, colChange{name: colName, newDef: newDef, risk: risk, reason: reason})
		} else if schema.NormalizeColDef(oldDef) != schema.NormalizeColDef(newDef) {
			risk, reason := assessTypeRisk(oldDef, newDef)
			changes = append(changes, colChange{name: colName, oldDef: oldDef, newDef: newDef, risk: risk, reason: reason})
		}
	}

	// _flattened tables have dynamic extra columns — only validate what the
	// SQL file defines, ignore any additional live columns.
	if !strings.HasSuffix(tableName, "_flattened") {
		for colName, oldDef := range liveCols {
			if _, inSQL := sqlCols[colName]; !inSQL {
				changes = append(changes, colChange{name: colName, oldDef: oldDef, risk: riskHigh, reason: "column to be removed"})
			}
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].name < changes[j].name })
	return changes
}

func planAlters(tableName string, changes []colChange) (riskLevel, []string) {
	overall := riskNone
	var alters []string
	for _, c := range changes {
		if c.risk > overall {
			overall = c.risk
		}
		switch {
		case c.oldDef == "":
			alters = append(alters, fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN %s;", tableName, c.newDef))
		case c.newDef == "":
			alters = append(alters, fmt.Sprintf("ALTER TABLE `%s` DROP COLUMN `%s`;", tableName, c.name))
		default:
			alters = append(alters, fmt.Sprintf("ALTER TABLE `%s` MODIFY COLUMN %s;", tableName, c.newDef))
		}
	}
	return overall, alters
}

// diagnosticsSession holds what both the menu and the command need: the reports
// and an open connection (closed by the caller) for row counts and fixes.
type diagnosticsSession struct {
	cfg     *Config
	remote  *server.Remote
	reports []tableReport
}

func (s *diagnosticsSession) mysqlCommand() string {
	return fmt.Sprintf(`MYSQL_PWD='%s' mysql -u %s %s`, s.cfg.DBPass, s.cfg.DBUser, s.cfg.DBName)
}

func collectDiagnostics(projectName string, saved *ProjectConfig) *diagnosticsSession {
	if saved == nil {
		cli.FatalExit(cli.Red("  ✗ No saved config for project " + projectName))
	}

	cfg := &Config{}
	cfg.ProjectName = projectName
	cfg.GitHubToken = saved.GitHubToken
	cfg.GitHubUser = saved.GitHubUser
	cfg.BackendFork = saved.GitHubUser + "/" + projectName + "-backend"
	cfg.ServerIP = saved.ServerIP
	cfg.SSHUser = saved.SSHUser
	cfg.SSHPass = saved.SSHPass
	cfg.SudoPass = saved.SudoPass
	cfg.DBName = saved.DBName
	cfg.DBUser = saved.DBUser
	cfg.DBPass = saved.DBPass

	if cfg.GitHubToken != "" {
		cmd := exec.Command("gh", "auth", "login", "--with-token")
		cmd.Stdin = strings.NewReader(cfg.GitHubToken + "\n")
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		_ = cmd.Run()
	}

	// Progress goes to stderr so that stdout carries only the report (JSON mode).
	fmt.Fprint(os.Stderr, "\n▶  "+cli.Bold("Fetching schema from GitHub")+"\n")
	sqlSchema, err := gh.ReadFile(cfg.BackendFork, sqlFile, trackBranch)
	if err != nil {
		cli.FatalExit(cli.Red("   ✗ " + err.Error()))
	}
	fmt.Fprintln(os.Stderr, cli.Green("   ✓ Done"))

	fmt.Fprint(os.Stderr, "\n▶  "+cli.Bold("Connecting to server")+"\n")
	remote, err := server.Connect(cfg.ServerIP, cfg.SSHUser, cfg.SSHPass, cfg.SudoPass)
	if err != nil {
		cli.FatalExit(cli.Red("   ✗ " + err.Error()))
	}
	fmt.Fprintln(os.Stderr, cli.Green("   ✓ Done"))

	fmt.Fprint(os.Stderr, "\n▶  "+cli.Bold("Fetching live database schema")+"\n")
	liveSchema, err := fetchLiveSchema(remote, cfg.DBUser, cfg.DBPass, cfg.DBName)
	if err != nil {
		remote.Close()
		cli.FatalExit(cli.Red("   ✗ " + err.Error()))
	}
	fmt.Fprintln(os.Stderr, cli.Green("   ✓ Done"))

	reports := compareSchemas(sqlSchema, liveSchema)
	for i := range reports {
		if reports[i].status == tableDifferences {
			reports[i].rowCount, reports[i].rowErr = queryRowCount(remote, cfg.DBUser, cfg.DBPass, cfg.DBName, reports[i].name)
		}
	}
	return &diagnosticsSession{cfg: cfg, remote: remote, reports: reports}
}

const diagnosticsSep = "────────────────────────────────────────────────────"

// runDiagnostics is the menu flow: print each table and offer to fix it.
func runDiagnostics(app *AppConfig, projectName string, saved *ProjectConfig) {
	s := collectDiagnostics(projectName, saved)
	defer s.remote.Close()

	printDiagnosticsHeader(s.cfg.DBName)
	for _, r := range s.reports {
		printTableReport(r)
		offerTableFix(s, r)
		fmt.Println(diagnosticsSep)
	}
	fmt.Println()
}

func printDiagnosticsHeader(dbName string) {
	fmt.Println()
	fmt.Println(cli.Bold(diagnosticsSep))
	fmt.Printf("  %s — %s\n", cli.Bold("Database Diagnostic Report"), cli.Cyan(dbName))
	fmt.Println(cli.Bold(diagnosticsSep))
}

func printTableReport(r tableReport) {
	fmt.Println()
	fmt.Printf("  Table: %s\n", cli.Bold(r.name))

	if r.status == tableExtra {
		fmt.Printf("  Status: %s\n", cli.Yellow("EXTRA — not in schema file (no action taken)"))
		return
	}

	fmt.Printf("  [SQL file]\n%s\n\n", r.schemaSQL)
	fmt.Printf("  [Live DB]\n%s\n\n", r.liveSQL)
	switch r.status {
	case tableMissing:
		fmt.Printf("  Status: %s\n", cli.Yellow("MISSING — not in database"))
		return
	case tableOK:
		fmt.Printf("  Status: %s\n", cli.Green("OK ✓"))
		return
	}

	fmt.Printf("  Status: %s\n", cli.Yellow("DIFFERENCES FOUND"))
	if r.rowErr != nil {
		fmt.Printf("  %s\n", cli.Yellow("⚠  Could not get row count: "+r.rowErr.Error()))
	} else {
		fmt.Printf("  Rows: %d\n", r.rowCount)
	}

	fmt.Println()
	fmt.Println("  Changes:")
	for _, c := range r.changes {
		var marker, def string
		switch {
		case c.oldDef == "":
			marker = cli.Green("+")
			def = c.newDef
		case c.newDef == "":
			marker = cli.Red("-")
			def = c.oldDef
		default:
			marker = cli.Yellow("~")
			def = c.newDef
		}
		fmt.Printf("    %s  %s\n       Risk: %s — %s\n", marker, def, c.risk.colored(), c.reason)
	}

	fmt.Println()
	if r.rowErr == nil && r.rowCount == 0 {
		fmt.Printf("  Risk level: %s (table is empty — safe to recreate)\n", cli.Green("Minimal"))
		return
	}
	fmt.Printf("  Overall risk: %s\n", r.risk.colored())
	fmt.Println()
	fmt.Println("  Generated SQL:")
	for _, a := range r.alters {
		fmt.Println("    " + a)
	}
	fmt.Println()
}

// offerTableFix asks whether to create, recreate or alter a table. Menu only.
func offerTableFix(s *diagnosticsSession, r tableReport) {
	mysqlCmd := s.mysqlCommand()

	switch {
	case r.status == tableMissing:
		if r.schemaSQL != "" && cli.Confirm("  Create this table?") {
			reportApply(s.remote.RunWithInput(mysqlCmd, r.schemaSQL+"\n"), "Table created.")
		}
	case r.status == tableDifferences && r.rowErr == nil && r.rowCount == 0:
		if r.schemaSQL != "" && cli.Confirm("  Recreate this table from schema?") {
			recreateSQL := fmt.Sprintf("DROP TABLE IF EXISTS `%s`;\n%s\n", r.name, r.schemaSQL)
			reportApply(s.remote.RunWithInput(mysqlCmd, recreateSQL), "Table recreated.")
		}
	case r.status == tableDifferences:
		if cli.Confirm("  Apply these changes?") {
			reportApply(s.remote.RunWithInput(mysqlCmd, strings.Join(r.alters, "\n")+"\n"), "Changes applied.")
		}
	}
}

func reportApply(err error, success string) {
	if err != nil {
		fmt.Println(cli.Red("   ✗ " + err.Error()))
		return
	}
	fmt.Println(cli.Green("   ✓ " + success))
}

// ─── Diagnostics command (non-interactive, report only) ───────────────────────

type jsonColumnChange struct {
	Column string `json:"column"`
	Old    string `json:"old,omitempty"`
	New    string `json:"new,omitempty"`
	Risk   string `json:"risk"`
	Reason string `json:"reason"`
}

type jsonTableReport struct {
	Name     string             `json:"name"`
	Status   string             `json:"status"`
	RowCount *int               `json:"row_count,omitempty"`
	Risk     string             `json:"risk,omitempty"`
	Changes  []jsonColumnChange `json:"changes,omitempty"`
	SQL      []string           `json:"sql,omitempty"`
}

type jsonDiagnosticsReport struct {
	Database string            `json:"database"`
	Tables   []jsonTableReport `json:"tables"`
}

func toJSONReport(dbName string, reports []tableReport) jsonDiagnosticsReport {
	out := jsonDiagnosticsReport{Database: dbName, Tables: []jsonTableReport{}}
	for _, r := range reports {
		t := jsonTableReport{Name: r.name, Status: r.status}
		switch r.status {
		case tableMissing:
			if r.schemaSQL != "" {
				t.SQL = []string{r.schemaSQL}
			}
		case tableDifferences:
			if r.rowErr == nil {
				n := r.rowCount
				t.RowCount = &n
			}
			t.Risk = r.risk.label()
			t.SQL = r.alters
			for _, c := range r.changes {
				t.Changes = append(t.Changes, jsonColumnChange{Column: c.name, Old: c.oldDef, New: c.newDef, Risk: c.risk.label(), Reason: c.reason})
			}
		}
		out.Tables = append(out.Tables, t)
	}
	return out
}

// runDiagnosticsReport prints the report without offering any fixes.
func runDiagnosticsReport(projectName string, saved *ProjectConfig, asJSON bool) {
	s := collectDiagnostics(projectName, saved)
	defer s.remote.Close()

	if asJSON {
		data, err := json.MarshalIndent(toJSONReport(s.cfg.DBName, s.reports), "", "  ")
		if err != nil {
			cli.FatalExit(cli.Red("  ✗ encoding report: " + err.Error()))
		}
		fmt.Println(string(data))
		return
	}

	printDiagnosticsHeader(s.cfg.DBName)
	for _, r := range s.reports {
		printTableReport(r)
		fmt.Println(diagnosticsSep)
	}
	fmt.Println()
}
