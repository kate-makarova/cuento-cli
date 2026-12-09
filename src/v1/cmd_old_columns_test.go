package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kate-makarova/cuento-cli/pkg/gh"
)

func TestOldColumns_OnlyRemovedLiveColumns(t *testing.T) {
	t.Parallel()

	sqlSchema := `
CREATE TABLE posts (
    id int auto_increment primary key,
    content text null,
    entity_id bigint null
);
CREATE TABLE backup_settings (
    id int not null
);
CREATE TABLE users (
    id int auto_increment primary key
);
CREATE TABLE character_flattened (
    id int not null
);`
	live := `
CREATE TABLE posts (
    id int auto_increment primary key,
    content text null,
    post_id bigint null,
    legacy varchar(10) null
);
CREATE TABLE backup_settings (
    id int not null,
    gdrive_key text null
);
CREATE TABLE users (
    id int auto_increment primary key
);
CREATE TABLE character_flattened (
    id int not null,
    field_name varchar(255) null
);
CREATE TABLE extra_table (
    id int not null
);`

	got := oldColumns(compareSchemas(sqlSchema, live))
	want := []oldColumn{
		{table: "backup_settings", column: "gdrive_key", origin: originUnknown},
		{table: "posts", column: "legacy", origin: originUnknown},
		{table: "posts", column: "post_id", origin: originUnknown},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected %+v, got %+v", want, got)
	}
}

func TestClassifyOldColumns(t *testing.T) {
	t.Parallel()

	// History newest first: c3 is the current schema, c2 removed drafts.post_id,
	// c1 is the oldest version.
	versions := map[string]string{
		"c3": "CREATE TABLE drafts (\n id int not null,\n entity_id int null\n);\nCREATE TABLE notes (\n id int not null,\n added_later int null\n);",
		"c2": "CREATE TABLE drafts (\n id int not null,\n post_id int null\n);\nCREATE TABLE notes (\n id int not null\n);",
		"c1": "CREATE TABLE drafts (\n id int not null,\n post_id int null\n);\nCREATE TABLE notes (\n id int not null,\n old_note text null\n);",
	}
	history := []gh.Commit{
		{SHA: "c3", Date: "2026-12-01T00:00:00Z"},
		{SHA: "c2", Date: "2026-11-01T00:00:00Z"},
		{SHA: "c1", Date: "2026-10-01T00:00:00Z"},
	}

	tests := []struct {
		name      string
		cols      []oldColumn
		wantOrig  []string
		wantDrop  []string // SHA of the removing commit per column, "" if none
		wantReads []string
	}{
		{
			name:      "column removed in the newest commit",
			cols:      []oldColumn{{table: "drafts", column: "post_id", origin: originUnknown}},
			wantOrig:  []string{originDropped},
			wantDrop:  []string{"c3"},
			wantReads: []string{"c3", "c2"},
		},
		{
			name:      "column removed in an older commit",
			cols:      []oldColumn{{table: "notes", column: "old_note", origin: originUnknown}},
			wantOrig:  []string{originDropped},
			wantDrop:  []string{"c2"},
			wantReads: []string{"c3", "c2", "c1"},
		},
		{
			name:      "column never in the schema",
			cols:      []oldColumn{{table: "drafts", column: "custom", origin: originUnknown}},
			wantOrig:  []string{originUnknown},
			wantDrop:  []string{""},
			wantReads: []string{"c3", "c2", "c1"},
		},
		{
			name:      "same column name in a different table",
			cols:      []oldColumn{{table: "notes", column: "post_id", origin: originUnknown}},
			wantOrig:  []string{originUnknown},
			wantDrop:  []string{""},
			wantReads: []string{"c3", "c2", "c1"},
		},
		{
			name:      "column in the newest upstream schema",
			cols:      []oldColumn{{table: "notes", column: "added_later", origin: originUnknown}},
			wantOrig:  []string{originUpstream},
			wantDrop:  []string{""},
			wantReads: []string{"c3"},
		},
		{
			name: "stops reading once every column is found",
			cols: []oldColumn{
				{table: "drafts", column: "post_id", origin: originUnknown},
				{table: "notes", column: "added_later", origin: originUnknown},
			},
			wantOrig:  []string{originDropped, originUpstream},
			wantDrop:  []string{"c3", ""},
			wantReads: []string{"c3", "c2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var reads []string
			read := func(sha string) (string, error) {
				reads = append(reads, sha)
				return versions[sha], nil
			}
			if err := classifyOldColumns(tt.cols, history, read); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			for i, c := range tt.cols {
				if c.origin != tt.wantOrig[i] {
					t.Errorf("%s.%s: expected origin %s, got %s", c.table, c.column, tt.wantOrig[i], c.origin)
				}
				if c.droppedIn.SHA != tt.wantDrop[i] {
					t.Errorf("%s.%s: expected removing commit %q, got %q", c.table, c.column, tt.wantDrop[i], c.droppedIn.SHA)
				}
			}
			if !reflect.DeepEqual(reads, tt.wantReads) {
				t.Errorf("expected reads %v, got %v", tt.wantReads, reads)
			}
		})
	}
}

func TestClassifyOldColumns_EmptyHistory(t *testing.T) {
	t.Parallel()
	cols := []oldColumn{{table: "drafts", column: "post_id", origin: originUnknown}}
	if err := classifyOldColumns(cols, nil, func(string) (string, error) { return "", nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cols[0].origin != originUnknown {
		t.Errorf("expected origin %s, got %s", originUnknown, cols[0].origin)
	}
}

func TestClassifyOldColumns_ReadError(t *testing.T) {
	t.Parallel()
	cols := []oldColumn{{table: "drafts", column: "post_id", origin: originUnknown}}
	history := []gh.Commit{{SHA: "c1"}}
	err := classifyOldColumns(cols, history, func(string) (string, error) { return "", errors.New("rate limited") })
	if err == nil || !strings.Contains(err.Error(), "c1") {
		t.Errorf("expected an error naming the commit, got %v", err)
	}
}

func TestDroppableColumns(t *testing.T) {
	t.Parallel()
	cols := []oldColumn{
		{table: "a", column: "x", origin: originDropped},
		{table: "a", column: "y", origin: originUnknown},
		{table: "b", column: "z", origin: originUpstream},
	}
	got := droppableColumns(cols)
	if len(got) != 1 || got[0].column != "x" {
		t.Errorf("expected only a.x, got %+v", got)
	}
}

func TestOldColumnSQL(t *testing.T) {
	t.Parallel()
	cols := []oldColumn{
		{table: "post_drafts", column: "post_id"},
		{table: "backup_settings", column: "gdrive_service_account_key"},
		{table: "post_drafts", column: "old_flag"},
	}

	tests := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "drop grouped per table",
			got:  dropColumnsSQL(cols),
			want: "ALTER TABLE `backup_settings` DROP COLUMN `gdrive_service_account_key`;\n" +
				"ALTER TABLE `post_drafts` DROP COLUMN `post_id`, DROP COLUMN `old_flag`;\n",
		},
		{
			name: "count filled values in one query",
			got:  countFilledSQL(cols[:2]),
			want: "SELECT (SELECT COUNT(*) FROM `post_drafts` WHERE `post_id` IS NOT NULL), " +
				"(SELECT COUNT(*) FROM `backup_settings` WHERE `gdrive_service_account_key` IS NOT NULL);\n",
		},
		{
			name: "backup covers each table once",
			got:  strings.Join(backupTables(cols), " "),
			want: "backup_settings post_drafts",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("expected\n%q\ngot\n%q", tt.want, tt.got)
			}
		})
	}
}

func TestFlagDropColumns(t *testing.T) {
	tests := []struct {
		name string
		flag bool
	}{
		{"report only without --apply", false},
		{"drops with --apply", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := flagDropColumns(tt.flag)(); got != tt.flag {
				t.Errorf("expected %v, got %v", tt.flag, got)
			}
		})
	}
}

func TestSetFilled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		out     string
		want    []int
		wantErr bool
	}{
		{"one count per column", "2104\t1\n", []int{2104, 1}, false},
		{"too few counts", "2104\n", nil, true},
		{"not a number", "2104\tNULL\n", nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cols := []oldColumn{{table: "post_drafts", column: "post_id"}, {table: "backup_settings", column: "key"}}
			err := setFilled([]*oldColumn{&cols[0], &cols[1]}, tt.out)
			if (err != nil) != tt.wantErr {
				t.Fatalf("expected error %v, got %v", tt.wantErr, err)
			}
			if tt.wantErr {
				return
			}
			for i, c := range cols {
				if c.filled != tt.want[i] {
					t.Errorf("%s: expected %d, got %d", c.column, tt.want[i], c.filled)
				}
			}
		})
	}
}
