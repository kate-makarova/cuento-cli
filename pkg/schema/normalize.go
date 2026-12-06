package schema

import (
	"regexp"
	"strings"
)

// Normalisation that lets a column definition from a .sql file be compared with the same column as
// MariaDB reports it (SHOW CREATE TABLE / mysqldump).

var (
	reNormWS = regexp.MustCompile(`\s+`)
	// MariaDB puts NOT NULL before DEFAULT; canonicalise to NOT NULL before DEFAULT.
	reDefaultBeforeNull = regexp.MustCompile(`(?i)\bdefault\s+(\S+)\s+not\s+null\b`)
	reCharsetSQL        = regexp.MustCompile(`(?i)\s+(character\s+set|charset|collate)\s+\S+`)
	// MariaDB 10.5+ drops display widths for integer types (int(11) → int).
	reIntWidth = regexp.MustCompile(`\b(tinyint|smallint|mediumint|int|integer|bigint|year)\(\d+\)`)
	// mysqldump moves inline PRIMARY KEY / UNIQUE [KEY] to separate constraint lines.
	reInlineKey = regexp.MustCompile(`\s+(primary\s+key|unique\s+key|unique)\b`)
	// NULL and DEFAULT NULL are semantically equivalent for nullable columns.
	// Match only when not preceded by NOT (which we protect with a placeholder).
	reNullClause = regexp.MustCompile(`\s+(default\s+)?null\b`)
	// MariaDB stores boolean/bool as tinyint(1).
	reBoolean = regexp.MustCompile(`\b(boolean|bool)\b`)
	// Matches decimal with or without precision — used to normalise bare decimal.
	reDecimal = regexp.MustCompile(`\bdecimal(\s*\([^)]*\))?`)
	// MariaDB stores json as longtext with a CHECK constraint.
	reJSON = regexp.MustCompile(`\bjson\b`)
	// Strip CHECK (...) including one level of nested parens: CHECK (json_valid(`col`))
	reCheckExpr = regexp.MustCompile(`\s+check\s*\((?:[^()]*|\([^()]*\))*\)`)
)

// NormalizeColDef canonicalises a column definition so equivalent definitions compare equal.
func NormalizeColDef(def string) string {
	def = strings.ReplaceAll(def, "`", "")
	def = reCharsetSQL.ReplaceAllString(def, "")
	def = strings.ToLower(strings.TrimSpace(def))
	def = strings.ReplaceAll(def, "current_timestamp()", "current_timestamp")
	// MariaDB stores boolean literals as integers.
	def = strings.ReplaceAll(def, "default false", "default 0")
	def = strings.ReplaceAll(def, "default true", "default 1")
	// MariaDB stores boolean as tinyint(1) — must run before reIntWidth so the
	// introduced tinyint(1) gets its display width stripped in the same pass.
	def = reBoolean.ReplaceAllString(def, "tinyint(1)")
	// Strip deprecated display widths from integer/year types.
	def = reIntWidth.ReplaceAllString(def, "$1")
	// Plain decimal without precision defaults to decimal(10,0) in MariaDB.
	def = reDecimal.ReplaceAllStringFunc(def, func(s string) string {
		if strings.Contains(s, "(") {
			return s
		}
		return "decimal(10,0)"
	})
	// MariaDB stores json as longtext with a CHECK constraint; treat them as equal.
	def = reJSON.ReplaceAllString(def, "longtext")
	def = reCheckExpr.ReplaceAllString(def, "")
	// AUTO_INCREMENT columns are implicitly NOT NULL; make it explicit so both
	// sides of the comparison carry "not null".
	if strings.Contains(def, "auto_increment") && !strings.Contains(def, "not null") {
		def = strings.Replace(def, "auto_increment", "not null auto_increment", 1)
	}
	// Canonicalise: MariaDB always emits NOT NULL before AUTO_INCREMENT.
	def = strings.ReplaceAll(def, "auto_increment not null", "not null auto_increment")
	// Inline PRIMARY KEY implies NOT NULL — make it explicit before stripping the keyword.
	if strings.Contains(def, "primary key") && !strings.Contains(def, "not null") {
		def = strings.Replace(def, "primary key", "not null primary key", 1)
	}
	// mysqldump moves inline PRIMARY KEY / UNIQUE to a separate constraint line.
	def = reInlineKey.ReplaceAllString(def, "")
	// NULL and DEFAULT NULL are equivalent. Protect "not null" with a placeholder
	// before stripping bare null / default null so it is not accidentally removed.
	// Canonicalise clause order: MariaDB emits NOT NULL before DEFAULT, but SQL
	// files often write DEFAULT first. Normalise to "not null default <val>".
	def = reDefaultBeforeNull.ReplaceAllString(def, "not null default $1")
	// NULL and DEFAULT NULL are equivalent. Protect "not null" with a placeholder
	// before stripping bare null / default null so it is not accidentally removed.
	def = strings.ReplaceAll(def, "not null", "\x01")
	def = reNullClause.ReplaceAllString(def, "")
	def = strings.ReplaceAll(def, "\x01", "not null")
	def = reNormWS.ReplaceAllString(def, " ")
	def = strings.ReplaceAll(def, ", ", ",")
	return strings.TrimSpace(def)
}

// CreateTableSQL returns the CREATE TABLE statement for tableName from fullSQL, ending in ";", or "".
func CreateTableSQL(fullSQL, tableName string) string {
	return createTableStatements(fullSQL)[strings.ToLower(tableName)]
}

// createTableStatements returns every CREATE TABLE statement in sql by lowercase table name, whole and
// ending in ";". reCreateTable stops at ENGINE, so the table options up to the semicolon are added
// back: cutting them left "...) ENGINE;", which MariaDB rejects.
func createTableStatements(sql string) map[string]string {
	stmts := map[string]string{}
	for _, loc := range reCreateTable.FindAllStringSubmatchIndex(sql, -1) {
		end := loc[1]
		if sql[end-1] != ';' {
			if i := strings.IndexByte(sql[end:], ';'); i >= 0 {
				end += i + 1
			} else {
				end = len(sql)
			}
		}
		stmt := strings.TrimSpace(sql[loc[0]:end])
		if !strings.HasSuffix(stmt, ";") {
			stmt += ";"
		}
		stmts[strings.ToLower(sql[loc[2]:loc[3]])] = stmt
	}
	return stmts
}
