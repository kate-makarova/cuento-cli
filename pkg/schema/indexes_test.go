package schema

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseIndexes_Forms(t *testing.T) {
	t.Parallel()
	sql := "CREATE TABLE users (\n" +
		"  id INT AUTO_INCREMENT PRIMARY KEY,\n" +
		"  username VARCHAR(255) NOT NULL,\n" +
		"  key_author INT NULL,\n" +
		"  index_col INT NULL,\n" +
		"  unique (username),\n" +
		"  index idx_users_author (key_author),\n" +
		"  KEY `idx_users_pair` (`key_author`, `index_col`),\n" +
		"  unique key uq_users_col (index_col),\n" +
		"  UNIQUE INDEX uq_users_both (username, index_col),\n" +
		"  constraint users_author_unique unique (key_author, username),\n" +
		"  CONSTRAINT fk_users_author FOREIGN KEY (key_author) REFERENCES users (id)\n" +
		");\n\n" +
		"CREATE INDEX users_name_index\n    ON users (username);\n" +
		"CREATE UNIQUE INDEX IF NOT EXISTS `uq_users_name` ON `users` (`username`);\n"

	want := map[string]indexDef{
		"username":            {unique: true, columns: []string{"username"}, inline: true},
		"idx_users_author":    {columns: []string{"key_author"}, inline: true},
		"idx_users_pair":      {columns: []string{"key_author", "index_col"}, inline: true},
		"uq_users_col":        {unique: true, columns: []string{"index_col"}, inline: true},
		"uq_users_both":       {unique: true, columns: []string{"username", "index_col"}, inline: true},
		"users_author_unique": {unique: true, columns: []string{"key_author", "username"}, inline: true},
		"users_name_index":    {columns: []string{"username"}},
		"uq_users_name":       {unique: true, columns: []string{"username"}},
	}
	got := parseIndexes(sql)["users"]
	if !reflect.DeepEqual(got, want) {
		t.Errorf("indexes =\n%+v\nwant\n%+v", got, want)
	}
	if cols := ParseTables(sql)["users"]; cols["key_author"] == "" || cols["index_col"] == "" {
		t.Errorf("key_author and index_col must stay columns, got %v", cols)
	}
}

func TestGenerateMigration_Indexes(t *testing.T) {
	t.Parallel()
	base := "CREATE TABLE posts (\n  id INT PRIMARY KEY,\n  topic_id INT NOT NULL,\n  author INT NOT NULL,\n" +
		"  index idx_posts_topic (topic_id)\n);\n"
	tests := []struct {
		name   string
		oldSQL string
		newSQL string
		want   []Step
	}{
		{
			name:   "new index on an existing table",
			oldSQL: base,
			newSQL: strings.Replace(base, "  index idx_posts_topic (topic_id)\n", "  index idx_posts_topic (topic_id),\n  UNIQUE KEY uq_posts_author (author, topic_id)\n", 1),
			want: []Step{{
				Forward: "CREATE UNIQUE INDEX IF NOT EXISTS `uq_posts_author` ON `posts` (`author`, `topic_id`);\n",
				Revert:  "DROP INDEX IF EXISTS `uq_posts_author` ON `posts`;\n",
			}},
		},
		{
			name:   "index with changed columns",
			oldSQL: base,
			newSQL: strings.Replace(base, "idx_posts_topic (topic_id)", "idx_posts_topic (topic_id, author)", 1),
			want: []Step{{
				Forward: "ALTER TABLE `posts` DROP INDEX IF EXISTS `idx_posts_topic`, ADD INDEX `idx_posts_topic` (`topic_id`, `author`);\n",
				Revert:  "ALTER TABLE `posts` DROP INDEX IF EXISTS `idx_posts_topic`, ADD INDEX `idx_posts_topic` (`topic_id`);\n",
			}},
		},
		{
			name:   "index made unique",
			oldSQL: base,
			newSQL: strings.Replace(base, "index idx_posts_topic", "unique index idx_posts_topic", 1),
			want: []Step{{
				Forward: "ALTER TABLE `posts` DROP INDEX IF EXISTS `idx_posts_topic`, ADD UNIQUE INDEX `idx_posts_topic` (`topic_id`);\n",
				Revert:  "ALTER TABLE `posts` DROP INDEX IF EXISTS `idx_posts_topic`, ADD INDEX `idx_posts_topic` (`topic_id`);\n",
			}},
		},
		{
			name:   "index removed from the file is left in place",
			oldSQL: base,
			newSQL: strings.Replace(base, ",\n  index idx_posts_topic (topic_id)", "", 1),
			want:   nil,
		},
		{
			name:   "standalone index on an existing table",
			oldSQL: base,
			newSQL: base + "CREATE INDEX posts_author_index\n    ON posts (author);\n",
			want: []Step{{
				Forward: "CREATE INDEX IF NOT EXISTS `posts_author_index` ON `posts` (`author`);\n",
				Revert:  "DROP INDEX IF EXISTS `posts_author_index` ON `posts`;\n",
			}},
		},
		{
			name:   "unchanged schema",
			oldSQL: base,
			newSQL: base,
			want:   nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := indexStepsOnly(GenerateMigration(tt.oldSQL, tt.newSQL))
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("index steps =\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

// indexStepsOnly drops the column steps a test schema change also makes.
func indexStepsOnly(steps []Step) []Step {
	var out []Step
	for _, s := range steps {
		if strings.Contains(s.Forward, "INDEX") && !strings.HasPrefix(s.Forward, "CREATE TABLE") {
			out = append(out, s)
		}
	}
	return out
}

func TestGenerateMigration_NewTableIndexes(t *testing.T) {
	t.Parallel()
	oldSQL := "CREATE TABLE a (\n  id INT PRIMARY KEY\n);\n"
	newSQL := oldSQL + "CREATE TABLE b (\n  id INT PRIMARY KEY,\n  a_id INT NOT NULL,\n  index idx_b_a (a_id)\n);\n" +
		"CREATE INDEX b_a_extra ON b (a_id, id);\n"
	steps := GenerateMigration(oldSQL, newSQL)
	if len(steps) != 2 {
		t.Fatalf("steps = %+v, want CREATE TABLE b and the standalone index only", steps)
	}
	if !strings.HasPrefix(steps[0].Forward, "CREATE TABLE b") {
		t.Errorf("step 1 = %q, want CREATE TABLE b", steps[0].Forward)
	}
	if want := "CREATE INDEX IF NOT EXISTS `b_a_extra` ON `b` (`a_id`, `id`);\n"; steps[1].Forward != want {
		t.Errorf("step 2 = %q, want %q", steps[1].Forward, want)
	}
}

func TestGenerateMigration_IndexAfterItsNewColumn(t *testing.T) {
	t.Parallel()
	oldSQL := "CREATE TABLE posts (\n  id INT PRIMARY KEY,\n  content TEXT NOT NULL\n);\n"
	newSQL := "CREATE TABLE posts (\n  id INT PRIMARY KEY,\n  content TEXT NOT NULL,\n  from_draft_id VARCHAR(36) NULL,\n" +
		"  INDEX idx_posts_from_draft_id (from_draft_id)\n);\n" +
		"INSERT IGNORE INTO posts (id, content) VALUES (1, 'seed');\n"
	steps := GenerateMigration(oldSQL, newSQL)
	if len(steps) != 3 {
		t.Fatalf("steps = %+v, want ADD COLUMN, CREATE INDEX, INSERT", steps)
	}
	if !strings.Contains(steps[0].Forward, "ADD COLUMN from_draft_id VARCHAR(36) NULL") {
		t.Errorf("step 1 = %q, want the ADD COLUMN", steps[0].Forward)
	}
	if want := "CREATE INDEX IF NOT EXISTS `idx_posts_from_draft_id` ON `posts` (`from_draft_id`);\n"; steps[1].Forward != want {
		t.Errorf("step 2 = %q, want %q", steps[1].Forward, want)
	}
	if !strings.HasPrefix(steps[2].Forward, "INSERT IGNORE") {
		t.Errorf("step 3 = %q, want the INSERT", steps[2].Forward)
	}
}
