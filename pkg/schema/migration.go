package schema

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// ─── SQL migration generator ──────────────────────────────────────────────────

var reCreateTable = regexp.MustCompile(
	`(?is)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` +
		"(?:`?(\\w+)`?)" +
		`\s*\(([\s\S]+?)\)\s*(?:ENGINE\b|;)`,
)

var reColumnName = regexp.MustCompile("^\\s*`?(\\w+)`?\\s+")
var rePKCols = regexp.MustCompile(`(?i)primary\s+key\s*\(([^)]+)\)`)

// reAddColumn matches a single-column "ALTER TABLE t ADD COLUMN def;" statement.
var reAddColumn = regexp.MustCompile(
	"(?i)ALTER\\s+TABLE\\s+`?(\\w+)`?\\s+ADD\\s+COLUMN\\s+(?:IF\\s+NOT\\s+EXISTS\\s+)?([^;,]+);")

// ParseTables returns map[tableName]map[columnName]fullColumnDef.
func ParseTables(sql string) map[string]map[string]string {
	tables := make(map[string]map[string]string)
	for _, m := range reCreateTable.FindAllStringSubmatch(sql, -1) {
		name := strings.ToLower(m[1])
		cols := make(map[string]string)
		body := m[2]
		var pkCols []string // columns that must be NOT NULL due to PK
		var lastCol string  // last parsed column name (for bare inline "primary key")
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(strings.TrimRight(line, ","))
			if line == "" {
				continue
			}
			upper := strings.ToUpper(line)
			// Bare "primary key" continuation (no parens) — belongs to the
			// column defined on the preceding line.
			if upper == "PRIMARY KEY" {
				if lastCol != "" {
					pkCols = append(pkCols, lastCol)
				}
				continue
			}
			// Skip constraint / index lines. Use word-boundary checks so column
			// names like key_author or index_col are not accidentally skipped.
			if strings.HasPrefix(upper, "PRIMARY ") ||
				strings.HasPrefix(upper, "UNIQUE ") || strings.HasPrefix(upper, "UNIQUE\t") ||
				upper == "KEY" || strings.HasPrefix(upper, "KEY ") || strings.HasPrefix(upper, "KEY\t") || strings.HasPrefix(upper, "KEY`") ||
				strings.HasPrefix(upper, "INDEX ") || strings.HasPrefix(upper, "INDEX\t") ||
				strings.HasPrefix(upper, "CONSTRAINT ") ||
				strings.HasPrefix(upper, "FOREIGN ") {
				continue
			}
			if cm := reColumnName.FindStringSubmatch(line); len(cm) > 1 {
				lastCol = strings.ToLower(cm[1])
				cols[lastCol] = line
			}
		}
		// Also collect PK columns from standalone PRIMARY KEY (...) lines.
		if pm := rePKCols.FindStringSubmatch(strings.ReplaceAll(body, "\n", " ")); pm != nil {
			for _, pkCol := range strings.Split(pm[1], ",") {
				pkCols = append(pkCols, strings.ToLower(strings.Trim(strings.TrimSpace(pkCol), "`")))
			}
		}
		// Primary key columns are implicitly NOT NULL — enforce it.
		for _, pk := range pkCols {
			if def, ok := cols[pk]; ok {
				upper := strings.ToUpper(def)
				if !strings.Contains(upper, "NOT NULL") {
					if strings.Contains(upper, " NULL") {
						def = regexp.MustCompile(`(?i)\bnull\b`).ReplaceAllString(def, "NOT NULL")
					} else {
						def += " NOT NULL"
					}
					cols[pk] = def
				}
			}
		}
		tables[name] = cols
	}
	addAlteredColumns(sql, tables)
	return tables
}

// addAlteredColumns adds the columns that the schema file adds with
// ALTER TABLE ... ADD COLUMN after creating the table.
func addAlteredColumns(sql string, tables map[string]map[string]string) {
	for _, m := range reAddColumn.FindAllStringSubmatch(sql, -1) {
		cols, ok := tables[strings.ToLower(m[1])]
		if !ok {
			continue
		}
		def := strings.Join(strings.Fields(m[2]), " ")
		if cm := reColumnName.FindStringSubmatch(def); len(cm) > 1 {
			cols[strings.ToLower(cm[1])] = def
		}
	}
}

// extractInserts returns all INSERT statements from sql (single- or multi-line).
// Each returned string is the full statement, whitespace-normalised, up to and
// including the terminating semicolon.
func extractInserts(sql string) []string {
	var inserts []string
	var current strings.Builder
	inInsert := false

	for _, line := range strings.Split(sql, "\n") {
		trimmed := strings.TrimSpace(line)
		if !inInsert {
			if strings.HasPrefix(strings.ToUpper(trimmed), "INSERT") {
				inInsert = true
				current.Reset()
			} else {
				continue
			}
		}
		if current.Len() > 0 {
			current.WriteByte(' ')
		}
		current.WriteString(trimmed)
		if strings.HasSuffix(trimmed, ";") {
			inserts = append(inserts, current.String())
			inInsert = false
		}
	}
	return inserts
}

var reFKRef = regexp.MustCompile(`(?i)REFERENCES\s+` + "`?(\\w+)`?")

// fkDeps returns the set of table names that tableDDL references via FOREIGN KEY.
func fkDeps(tableDDL string) map[string]bool {
	deps := map[string]bool{}
	for _, m := range reFKRef.FindAllStringSubmatch(tableDDL, -1) {
		deps[strings.ToLower(m[1])] = true
	}
	return deps
}

// topoSort returns newTableNames ordered so that every table appears after the
// tables it depends on (via FK). Tables with no ordering constraint are sorted
// alphabetically for determinism.
func topoSort(newTableNames []string, ddlOf map[string]string) []string {
	deps := make(map[string]map[string]bool, len(newTableNames))
	newSet := make(map[string]bool, len(newTableNames))
	for _, t := range newTableNames {
		newSet[t] = true
	}
	for _, t := range newTableNames {
		d := fkDeps(ddlOf[t])
		// Only count deps that are also new tables (existing tables are already there).
		filtered := map[string]bool{}
		for ref := range d {
			if newSet[ref] && ref != t {
				filtered[ref] = true
			}
		}
		deps[t] = filtered
	}

	var sorted []string
	visited := map[string]bool{}
	var visit func(t string)
	visit = func(t string) {
		if visited[t] {
			return
		}
		visited[t] = true
		refs := make([]string, 0, len(deps[t]))
		for r := range deps[t] {
			refs = append(refs, r)
		}
		sort.Strings(refs)
		for _, r := range refs {
			visit(r)
		}
		sorted = append(sorted, t)
	}
	alpha := make([]string, len(newTableNames))
	copy(alpha, newTableNames)
	sort.Strings(alpha)
	for _, t := range alpha {
		visit(t)
	}
	return sorted
}

// parseTablePKs returns the primary-key column set for each table.
func parseTablePKs(sql string) map[string][]string {
	pks := make(map[string][]string)
	for _, m := range reCreateTable.FindAllStringSubmatch(sql, -1) {
		name := strings.ToLower(m[1])
		body := m[2]
		var pkCols []string
		// Standalone PRIMARY KEY (col, ...) clause takes precedence.
		if pm := rePKCols.FindStringSubmatch(strings.ReplaceAll(body, "\n", " ")); pm != nil {
			for _, c := range strings.Split(pm[1], ",") {
				pkCols = append(pkCols, strings.ToLower(strings.Trim(strings.TrimSpace(c), "`")))
			}
		} else {
			// Fall back to inline PRIMARY KEY on a column line.
			for _, line := range strings.Split(body, "\n") {
				line = strings.TrimSpace(strings.TrimRight(line, ","))
				upper := strings.ToUpper(line)
				if strings.HasPrefix(upper, "PRIMARY ") || strings.HasPrefix(upper, "UNIQUE ") ||
					strings.HasPrefix(upper, "KEY ") || strings.HasPrefix(upper, "INDEX ") ||
					strings.HasPrefix(upper, "CONSTRAINT ") || strings.HasPrefix(upper, "FOREIGN ") {
					continue
				}
				if cm := reColumnName.FindStringSubmatch(line); len(cm) > 1 {
					if strings.Contains(upper, "PRIMARY KEY") {
						pkCols = append(pkCols, strings.ToLower(cm[1]))
					}
				}
			}
		}
		pks[name] = pkCols
	}
	return pks
}

func pkSetsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as, bs := make([]string, len(a)), make([]string, len(b))
	copy(as, a)
	copy(bs, b)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// Step holds one forward migration statement and its corresponding
// revert statement (empty string means no revert is needed).
type Step struct {
	Forward string
	Revert  string
}

// GenerateMigration compares two SQL schemas and returns an ordered list of
// migration steps, each with a forward statement and a revert statement so
// that any partially-applied migration can be undone.
func GenerateMigration(oldSQL, newSQL string) []Step {
	oldTables := ParseTables(oldSQL)
	newTables := ParseTables(newSQL)
	oldPKs := parseTablePKs(oldSQL)
	newPKs := parseTablePKs(newSQL)

	// Collect DDL blocks for new tables and sort them by FK dependency order.
	newTableDDL := createTableStatements(newSQL)
	var newTableNames []string
	for tableName := range newTables {
		if _, exists := oldTables[tableName]; !exists {
			newTableNames = append(newTableNames, tableName)
		}
	}
	orderedNew := topoSort(newTableNames, newTableDDL)

	var steps []Step

	for _, tableName := range orderedNew {
		if ddl, ok := newTableDDL[tableName]; ok {
			steps = append(steps, Step{
				Forward: ddl + "\n",
				Revert:  fmt.Sprintf("DROP TABLE IF EXISTS `%s`;\n", tableName),
			})
		}
	}

	// Sort table names for deterministic output.
	tableNames := make([]string, 0, len(newTables))
	for t := range newTables {
		tableNames = append(tableNames, t)
	}
	sort.Strings(tableNames)

	for _, tableName := range tableNames {
		newCols := newTables[tableName]
		oldCols, exists := oldTables[tableName]
		if !exists {
			continue
		}

		pkChanged := len(oldPKs[tableName]) > 0 && !pkSetsEqual(oldPKs[tableName], newPKs[tableName])

		// fwdOps and revOps are built in parallel; revOps will be reversed when
		// assembling the revert ALTER TABLE statement.
		var fwdOps, revOps []string

		if pkChanged {
			quoted := make([]string, len(oldPKs[tableName]))
			for i, col := range oldPKs[tableName] {
				quoted[i] = "`" + col + "`"
			}
			fwdOps = append(fwdOps, "DROP PRIMARY KEY")
			revOps = append(revOps, fmt.Sprintf("ADD PRIMARY KEY (%s)", strings.Join(quoted, ", ")))
		}

		// Sort column names for deterministic output.
		colNames := make([]string, 0, len(newCols))
		for c := range newCols {
			colNames = append(colNames, c)
		}
		sort.Strings(colNames)

		for _, colName := range colNames {
			colDef := newCols[colName]
			cleanDef := strings.Join(strings.Fields(colDef), " ")
			if oldDef, known := oldCols[colName]; !known {
				fwdOps = append(fwdOps, fmt.Sprintf("ADD COLUMN %s", cleanDef))
				revOps = append(revOps, fmt.Sprintf("DROP COLUMN `%s`", colName))
			} else if NormalizeColDef(oldDef) != NormalizeColDef(colDef) {
				cleanOldDef := strings.Join(strings.Fields(oldDef), " ")
				fwdOps = append(fwdOps, fmt.Sprintf("MODIFY COLUMN %s", cleanDef))
				revOps = append(revOps, fmt.Sprintf("MODIFY COLUMN %s", cleanOldDef))
			}
		}

		if len(fwdOps) > 0 {
			// Reverse revOps so we undo operations in the opposite order they were applied.
			for i, j := 0, len(revOps)-1; i < j; i, j = i+1, j-1 {
				revOps[i], revOps[j] = revOps[j], revOps[i]
			}
			steps = append(steps, Step{
				Forward: fmt.Sprintf("ALTER TABLE `%s`\n  %s;\n", tableName, strings.Join(fwdOps, ",\n  ")),
				Revert:  fmt.Sprintf("ALTER TABLE `%s`\n  %s;\n", tableName, strings.Join(revOps, ",\n  ")),
			})
		}
	}

	// Find INSERT statements present in new but not in old.
	// No revert: INSERT IGNORE is idempotent seed data; reverting risks deleting
	// rows that pre-existed the migration.
	oldInserts := make(map[string]bool)
	for _, ins := range extractInserts(oldSQL) {
		oldInserts[ins] = true
	}
	for _, ins := range extractInserts(newSQL) {
		if !oldInserts[ins] {
			steps = append(steps, Step{
				Forward: ins + "\n",
				Revert:  "",
			})
		}
	}

	return steps
}
