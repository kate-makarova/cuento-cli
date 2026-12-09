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

func TestParseTables_AlterAddColumn(t *testing.T) {
	t.Parallel()
	sql := "CREATE TABLE public_keys (\n  id INT PRIMARY KEY\n);\n" +
		"CREATE TABLE messages (\n  id INT PRIMARY KEY\n);\n" +
		"-- key versioning\n" +
		"ALTER TABLE public_keys ADD COLUMN is_active boolean not null default true;\n" +
		"ALTER TABLE `messages` ADD COLUMN IF NOT EXISTS\n    author_key_id int null;\n" +
		"ALTER TABLE messages\n    ADD CONSTRAINT fk_author foreign key (author_key_id) references public_keys (id);\n" +
		"ALTER TABLE ghosts ADD COLUMN note text null;\n"
	tables := ParseTables(sql)

	tests := []struct {
		table, column, want string
	}{
		{"public_keys", "is_active", "is_active boolean not null default true"},
		{"messages", "author_key_id", "author_key_id int null"},
	}
	for _, tt := range tests {
		if got := tables[tt.table][tt.column]; got != tt.want {
			t.Errorf("%s.%s = %q, want %q", tt.table, tt.column, got, tt.want)
		}
	}
	if _, ok := tables["messages"]["fk_author"]; ok {
		t.Error("ADD CONSTRAINT must not become a column")
	}
	if _, ok := tables["ghosts"]; ok {
		t.Error("ADD COLUMN on a table the file never creates must be ignored")
	}
}

func TestGenerateMigration_AlterAddColumn(t *testing.T) {
	t.Parallel()
	oldSQL := "CREATE TABLE public_keys (\n  id INT PRIMARY KEY\n);\n"
	newSQL := oldSQL + "ALTER TABLE public_keys ADD COLUMN is_active boolean not null default true;\n"
	steps := GenerateMigration(oldSQL, newSQL)
	if len(steps) != 1 || !strings.Contains(steps[0].Forward, "ADD COLUMN is_active boolean not null default true") {
		t.Errorf("steps = %+v, want one ADD COLUMN is_active", steps)
	}
}
