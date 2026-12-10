package schema

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// indexDef is one index of a table as a schema file declares it.
type indexDef struct {
	unique  bool
	columns []string // lowercase, without backticks
	inline  bool     // declared inside CREATE TABLE, so a new table gets it with its DDL
}

func (d indexDef) sameAs(o indexDef) bool {
	return d.unique == o.unique && strings.Join(d.columns, ",") == strings.Join(o.columns, ",")
}

func (d indexDef) kind() string {
	if d.unique {
		return "UNIQUE INDEX"
	}
	return "INDEX"
}

// columnList renders "(`a`, `b`)".
func (d indexDef) columnList() string {
	quoted := make([]string, len(d.columns))
	for i, c := range d.columns {
		quoted[i] = "`" + c + "`"
	}
	return "(" + strings.Join(quoted, ", ") + ")"
}

// rebuild renders one ALTER TABLE that replaces the index named name with d.
func (d indexDef) rebuild(table, name string) string {
	return fmt.Sprintf("ALTER TABLE `%s` DROP INDEX IF EXISTS `%s`, ADD %s `%s` %s;\n", table, name, d.kind(), name, d.columnList())
}

// isIndexOrConstraintLine reports whether a line inside CREATE TABLE declares a key, index or
// constraint rather than a column. upper is the trimmed line in upper case. The word-boundary
// checks keep columns such as key_author or index_col from being mistaken for keys.
func isIndexOrConstraintLine(upper string) bool {
	return strings.HasPrefix(upper, "PRIMARY ") ||
		strings.HasPrefix(upper, "UNIQUE ") || strings.HasPrefix(upper, "UNIQUE\t") || strings.HasPrefix(upper, "UNIQUE(") ||
		upper == "KEY" || strings.HasPrefix(upper, "KEY ") || strings.HasPrefix(upper, "KEY\t") || strings.HasPrefix(upper, "KEY`") ||
		strings.HasPrefix(upper, "INDEX ") || strings.HasPrefix(upper, "INDEX\t") ||
		strings.HasPrefix(upper, "CONSTRAINT ") ||
		strings.HasPrefix(upper, "FOREIGN ")
}

// "[UNIQUE] KEY|INDEX [name] (cols)"
var reKeyLine = regexp.MustCompile("(?i)^(unique\\s+)?(?:key|index)\\s*(?:`?(\\w+)`?\\s*)?\\(([^)]+)\\)")

// "[CONSTRAINT name] UNIQUE [KEY|INDEX] [name] (cols)"
var reUniqueLine = regexp.MustCompile("(?i)^(?:constraint\\s+`?(\\w+)`?\\s+)?unique(?:\\s+(?:key|index))?\\s*(?:`?(\\w+)`?\\s*)?\\(([^)]+)\\)")

// "CREATE [UNIQUE] INDEX [IF NOT EXISTS] name ON table (cols)", possibly over several lines.
var reCreateIndex = regexp.MustCompile(
	"(?is)CREATE\\s+(UNIQUE\\s+)?INDEX\\s+(?:IF\\s+NOT\\s+EXISTS\\s+)?`?(\\w+)`?\\s+ON\\s+`?(\\w+)`?\\s*\\(([^)]+)\\)")

func splitIndexColumns(cols string) []string {
	parts := strings.Split(cols, ",")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.ToLower(strings.Trim(strings.TrimSpace(p), "`"))
	}
	return out
}

// parseInlineIndex reads an index declared on one line inside CREATE TABLE. A primary key or
// foreign key is not an index here. An unnamed index gets its first column's name, as in MariaDB.
func parseInlineIndex(line string) (string, indexDef, bool) {
	var unique bool
	var name, cols string
	if m := reKeyLine.FindStringSubmatch(line); m != nil {
		unique, name, cols = m[1] != "", m[2], m[3]
	} else if m := reUniqueLine.FindStringSubmatch(line); m != nil {
		unique, name, cols = true, m[2], m[3]
		if name == "" {
			name = m[1]
		}
	} else {
		return "", indexDef{}, false
	}
	def := indexDef{unique: unique, columns: splitIndexColumns(cols), inline: true}
	if name == "" {
		name = def.columns[0]
	}
	return strings.ToLower(name), def, true
}

// parseIndexes returns map[tableName]map[indexName]indexDef for every index the schema file declares,
// inside CREATE TABLE or with a separate CREATE INDEX.
func parseIndexes(sql string) map[string]map[string]indexDef {
	indexes := make(map[string]map[string]indexDef)
	add := func(table, name string, def indexDef) {
		if indexes[table] == nil {
			indexes[table] = make(map[string]indexDef)
		}
		indexes[table][name] = def
	}
	for _, m := range reCreateTable.FindAllStringSubmatch(sql, -1) {
		table := strings.ToLower(m[1])
		for _, line := range strings.Split(m[2], "\n") {
			line = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(line), ","))
			if !isIndexOrConstraintLine(strings.ToUpper(line)) {
				continue
			}
			if name, def, ok := parseInlineIndex(line); ok {
				add(table, name, def)
			}
		}
	}
	for _, m := range reCreateIndex.FindAllStringSubmatch(sql, -1) {
		add(strings.ToLower(m[3]), strings.ToLower(m[2]), indexDef{unique: m[1] != "", columns: splitIndexColumns(m[4])})
	}
	return indexes
}

// indexSteps creates the indexes newSQL declares that oldSQL does not, and rebuilds the ones whose
// columns or uniqueness changed. Indexes dropped from the file are left in place, as dropped columns
// are. IF [NOT] EXISTS keeps a step from failing on a database where the index was already added
// by hand.
func indexSteps(oldSQL, newSQL string, oldTables map[string]map[string]string) []Step {
	oldIndexes := parseIndexes(oldSQL)
	newIndexes := parseIndexes(newSQL)

	tables := make([]string, 0, len(newIndexes))
	for t := range newIndexes {
		tables = append(tables, t)
	}
	sort.Strings(tables)

	var steps []Step
	for _, table := range tables {
		_, tableExisted := oldTables[table]
		names := make([]string, 0, len(newIndexes[table]))
		for n := range newIndexes[table] {
			names = append(names, n)
		}
		sort.Strings(names)

		for _, name := range names {
			def := newIndexes[table][name]
			if !tableExisted && def.inline {
				continue // created with the table
			}
			oldDef, known := oldIndexes[table][name]
			switch {
			case !known:
				steps = append(steps, Step{
					Forward: fmt.Sprintf("CREATE %s IF NOT EXISTS `%s` ON `%s` %s;\n", def.kind(), name, table, def.columnList()),
					Revert:  fmt.Sprintf("DROP INDEX IF EXISTS `%s` ON `%s`;\n", name, table),
				})
			case !def.sameAs(oldDef):
				steps = append(steps, Step{
					Forward: def.rebuild(table, name),
					Revert:  oldDef.rebuild(table, name),
				})
			}
		}
	}
	return steps
}
