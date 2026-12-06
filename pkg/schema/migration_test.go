package schema

import (
	"strings"
	"testing"
)

func TestGenerateMigration_NewTableKeepsTableOptions(t *testing.T) {
	t.Parallel()
	oldSQL := "CREATE TABLE a (\n  id INT PRIMARY KEY\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;\n"
	newSQL := oldSQL + "\nCREATE TABLE IF NOT EXISTS b (\n  id INT PRIMARY KEY,\n  note VARCHAR(10) NULL\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;\n"
	steps := GenerateMigration(oldSQL, newSQL)
	if len(steps) != 1 {
		t.Fatalf("steps = %+v, want one CREATE TABLE", steps)
	}
	want := "CREATE TABLE IF NOT EXISTS b (\n  id INT PRIMARY KEY,\n  note VARCHAR(10) NULL\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;\n"
	if steps[0].Forward != want {
		t.Errorf("Forward = %q, want %q", steps[0].Forward, want)
	}
}

func TestGenerateMigration_NewTableWithoutOptions(t *testing.T) {
	t.Parallel()
	steps := GenerateMigration("", "CREATE TABLE b (\n  id INT PRIMARY KEY\n);\n")
	if len(steps) != 1 || steps[0].Forward != "CREATE TABLE b (\n  id INT PRIMARY KEY\n);\n" {
		t.Errorf("steps = %+v, want the statement with one semicolon", steps)
	}
}

func TestCreateTableSQL(t *testing.T) {
	t.Parallel()
	sql := "CREATE TABLE a (\n  id INT\n) ENGINE=InnoDB;\n\nCREATE TABLE `B` (\n  id INT\n);\n\nCREATE TABLE c (\n  id INT\n) ENGINE=InnoDB"
	tests := map[string]string{
		"a":       "CREATE TABLE a (\n  id INT\n) ENGINE=InnoDB;",
		"b":       "CREATE TABLE `B` (\n  id INT\n);",
		"c":       "CREATE TABLE c (\n  id INT\n) ENGINE=InnoDB;",
		"missing": "",
	}
	for table, want := range tests {
		if got := CreateTableSQL(sql, table); got != want {
			t.Errorf("CreateTableSQL(%q) = %q, want %q", table, got, want)
		}
	}
	if strings.Contains(CreateTableSQL(sql, "a"), "CREATE TABLE `B`") {
		t.Error("a statement must stop at its own semicolon")
	}
}
