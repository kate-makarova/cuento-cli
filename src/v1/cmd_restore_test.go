package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The same cases as the platform import's TestFilterDumpLine, so the two filters stay in step.
func TestFilterDumpLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, line, want string
		wantErr          bool
	}{
		{"rows unchanged", "INSERT INTO `posts` VALUES (1,'DEFINER=`x`@`y` USE z');\n", "INSERT INTO `posts` VALUES (1,'DEFINER=`x`@`y` USE z');\n", false},
		{"create database dropped", "CREATE DATABASE /*!32312 IF NOT EXISTS*/ `f4` /*!40100 DEFAULT CHARACTER SET utf8mb4 */;\n", "", false},
		{"use dropped", "USE `f4`;\n", "", false},
		{"trigger definer removed",
			"/*!50003 CREATE*/ /*!50017 DEFINER=`f4`@`%`*/ /*!50003 TRIGGER trg AFTER INSERT ON t FOR EACH ROW BEGIN\n",
			"/*!50003 CREATE*/ /*!50003 TRIGGER trg AFTER INSERT ON t FOR EACH ROW BEGIN\n", false},
		{"view definer removed, security kept",
			"/*!50013 DEFINER=`cuento`@`%` SQL SECURITY DEFINER */\n",
			"SQL SECURITY DEFINER */\n", false},
		{"plain definer removed", "CREATE DEFINER=`root`@`localhost` TRIGGER x BEFORE UPDATE ON t\n", "CREATE TRIGGER x BEFORE UPDATE ON t\n", false},
		{"delimiter kept", "DELIMITER ;;\n", "DELIMITER ;;\n", false},
		{"table unchanged", "CREATE TABLE `users` (\n", "CREATE TABLE `users` (\n", false},
		{"shell refused", "\\! touch /tmp/x\n", "", true},
		{"system refused", "system rm -rf /\n", "", true},
		{"source refused", "source /etc/passwd\n", "", true},
		{"tee refused", "  tee /tmp/out\n", "", true},
		{"connect refused", "connect other_db;\n", "", true},
		{"systemic column name kept", "  `systemic` int(11) DEFAULT NULL,\n", "  `systemic` int(11) DEFAULT NULL,\n", false},
	}
	for _, tt := range tests {
		got, err := filterDumpLine([]byte(tt.line))
		if (err != nil) != tt.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tt.name, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && string(got) != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

const sampleDump = "-- MariaDB dump\n" +
	"CREATE DATABASE /*!32312 IF NOT EXISTS*/ `f4`;\n" +
	"USE `f4`;\n" +
	"DROP TABLE IF EXISTS `global_settings`;\n" +
	"CREATE TABLE `global_settings` (\n  `setting_name` varchar(100) NOT NULL\n);\n" +
	"INSERT INTO `global_settings` VALUES ('domain','old.cuento.ca');\n" +
	"CREATE TABLE `artifact_main` (\n  `id` int(11) NOT NULL\n);\n" +
	"/*!50003 CREATE*/ /*!50017 DEFINER=`f4`@`%`*/ /*!50003 TRIGGER artifact_main_bi BEFORE INSERT ON artifact_main FOR EACH ROW BEGIN\n" +
	"END */;;\n"

func gzipBytes(t *testing.T, data string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write([]byte(data))
	gz.Close()
	return buf.Bytes()
}

func TestFilterDump(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		input        []byte
		wantErr      string
		wantTables   int
		wantDefiners int
	}{
		{name: "plain dump", input: []byte(sampleDump), wantTables: 2, wantDefiners: 1},
		{name: "gzipped dump", input: gzipBytes(t, sampleDump), wantTables: 2, wantDefiners: 1},
		{name: "not a Cuento dump", input: []byte("CREATE TABLE `orders` (\n`id` int\n);\n"), wantErr: "not a Cuento database dump"},
		{name: "client command reports its line", input: []byte("CREATE TABLE `global_settings` (\n);\n\\! rm -rf /\n"), wantErr: "line 3"},
		{name: "broken gzip", input: append([]byte{0x1f, 0x8b}, "garbage"...), wantErr: "gzip"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			s, err := filterDump(bytes.NewReader(tt.input), &out)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to mention %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.tables != tt.wantTables || s.definers != tt.wantDefiners {
				t.Errorf("summary = %+v, want %d tables, %d definers", s, tt.wantTables, tt.wantDefiners)
			}
			got := out.String()
			for _, gone := range []string{"CREATE DATABASE", "USE `f4`", "DEFINER=`f4`"} {
				if strings.Contains(got, gone) {
					t.Errorf("filtered dump still has %q", gone)
				}
			}
			if !strings.Contains(got, "INSERT INTO `global_settings` VALUES ('domain','old.cuento.ca');") {
				t.Error("rows were changed")
			}
		})
	}
}

type tarItem struct {
	name     string
	typeflag byte
	body     string
}

func tarGz(t *testing.T, items []tarItem) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, it := range items {
		h := &tar.Header{Name: it.name, Typeflag: it.typeflag, Mode: 0644, Size: int64(len(it.body))}
		if it.typeflag != tar.TypeReg {
			h.Size = 0
			h.Mode = 0755
		}
		if it.typeflag == tar.TypeSymlink {
			h.Linkname = "/etc/passwd"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if it.typeflag == tar.TypeReg {
			tw.Write([]byte(it.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// A forum's own archive, as the Backup page and the platform write it.
var forumArchive = []tarItem{
	{"main_style.css", tar.TypeReg, "main"},
	{"main_style_2026-01-15_14-30-00.css", tar.TypeReg, "old main"},
	{"custom_style.css", tar.TypeReg, "custom"},
	{"favicon.ico", tar.TypeReg, "icon"},
	{"assets/", tar.TypeDir, ""},
	{"assets/bg.png", tar.TypeReg, "png"},
	{"reactions/heart.png", tar.TypeReg, "heart"},
	{"avatars/user/2.jpg", tar.TypeReg, "avatar"},
	{"._main_style.css", tar.TypeReg, "mac"},
}

// scriptArchive is forumArchive for the server-side script tests. macOS bsdtar reads a "._"
// entry as metadata of the next one, so its macOS stand-in is .DS_Store; GNU tar on the server
// treats both alike.
var scriptArchive = append(forumArchive[:len(forumArchive)-1:len(forumArchive)-1],
	tarItem{".DS_Store", tar.TypeReg, "mac"}, tarItem{"assets/.DS_Store", tar.TypeReg, "mac"})

func TestCheckFilesArchive_Accepts(t *testing.T) {
	t.Parallel()
	s, err := checkFilesArchive(bytes.NewReader(tarGz(t, forumArchive)))
	if err != nil {
		t.Fatal(err)
	}
	if s.files != 7 || s.byFolder["."] != 4 || s.byFolder["assets"] != 1 || s.byFolder["avatars"] != 1 {
		t.Errorf("summary = %+v", s)
	}
}

func TestCheckFilesArchive_Refuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		items []tarItem
	}{
		{"path escape", []tarItem{{"assets/../../etc/cron.d/x", tar.TypeReg, "x"}}},
		{"absolute path", []tarItem{{"/etc/passwd", tar.TypeReg, "x"}}},
		{"symlink", []tarItem{{"avatars/link", tar.TypeSymlink, ""}}},
		{"other file", []tarItem{{"index.html", tar.TypeReg, "<html>"}}},
		{"other directory", []tarItem{{"backend/run.sh", tar.TypeReg, "x"}}},
		{"stylesheet in a subdirectory", []tarItem{{"x/main_style.css", tar.TypeReg, "x"}}},
		{"no forum files", []tarItem{{".DS_Store", tar.TypeReg, "mac"}}},
	}
	for _, tt := range tests {
		if _, err := checkFilesArchive(bytes.NewReader(tarGz(t, tt.items))); err == nil {
			t.Errorf("%s: expected an error", tt.name)
		}
	}
	if _, err := checkFilesArchive(strings.NewReader("not gzip")); err == nil {
		t.Error("not gzip: expected an error")
	}
}

// The archive download-files makes must pass the restore check.
func TestCheckFilesArchive_TakesDownloadFilesArchive(t *testing.T) {
	t.Parallel()
	public := t.TempDir()
	writeFiles(t, public, "main_style.css", "custom_style_2026-01-01_00-00-00.css", "favicon.ico",
		"assets/a.png", "reactions/r.png", "avatars/user/2.jpg")
	data, err := runFilesScript(t, filesLayout{publicDir: public, avatarDir: filepath.Join(public, "avatars")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := checkFilesArchive(bytes.NewReader(data)); err != nil {
		t.Errorf("restore refused the download-files archive: %v", err)
	}
}

func TestCleanLocalPath(t *testing.T) {
	t.Parallel()
	home, _ := os.UserHomeDir()
	tests := []struct{ in, want string }{
		{"/tmp/dump.sql", "/tmp/dump.sql"},
		{"  /tmp/dump.sql  ", "/tmp/dump.sql"},
		{"'/tmp/my dump.sql'", "/tmp/my dump.sql"},
		{`"/tmp/my dump.sql"`, "/tmp/my dump.sql"},
		{`/tmp/my\ dump.sql`, "/tmp/my dump.sql"},
		{"~/Downloads/files.tar.gz", home + "/Downloads/files.tar.gz"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := cleanLocalPath(tt.in); got != tt.want {
			t.Errorf("cleanLocalPath(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// ── The server-side script, run locally with stand-ins for sudo, systemctl, mysql and chown ──

type scriptEnv struct {
	root, dir, public, avatars, log string
	plan                            restorePlan
}

// newScriptEnv prepares the upload folder and a PATH of stand-ins that log their calls.
// mysql saves its standard input and answers the collation query; failMysql makes the
// load fail.
func newScriptEnv(t *testing.T, separateAvatars, failMysql bool) *scriptEnv {
	t.Helper()
	root := t.TempDir()
	e := &scriptEnv{root: root, dir: filepath.Join(root, "upload"), public: filepath.Join(root, "public"),
		log: filepath.Join(root, "calls.log")}
	e.avatars = filepath.Join(e.public, "avatars")
	if separateAvatars {
		e.avatars = filepath.Join(root, "images")
	}
	if err := os.MkdirAll(e.dir, 0700); err != nil {
		t.Fatal(err)
	}
	writeFiles(t, e.public, "index.html", "assets/kept.png")

	bin := filepath.Join(root, "bin")
	mysqlBody := `echo "mysql $*" >> "$LOG"
case "$*" in
  *"-N -e"*) echo utf8mb4_general_ci ;;
  *"-e"*) ;;
  *) cat >> "$ROOT/loaded.sql" ;;
esac`
	if failMysql {
		mysqlBody = `echo "mysql $*" >> "$LOG"; cat > /dev/null; echo "ERROR 1064 at line 3" >&2; exit 1`
	}
	stubs := map[string]string{
		"sudo":      `"$@"`,
		"systemctl": `echo "systemctl $*" >> "$LOG"`,
		"chown":     `echo "chown $*" >> "$LOG"`,
		"mysql":     mysqlBody,
	}
	for name, body := range stubs {
		writeExecutable(t, filepath.Join(bin, name), "#!/bin/bash\n"+body+"\n")
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("LOG", e.log)
	t.Setenv("ROOT", root)

	e.plan = restorePlan{dir: e.dir, layout: filesLayout{publicDir: e.public, avatarDir: e.avatars},
		dbUser: "cuento", dbPass: "it's secret", dbName: "cuento", domain: "forum.example.com"}
	return e
}

func writeExecutable(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0755); err != nil {
		t.Fatal(err)
	}
}

func (e *scriptEnv) upload(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.dir, name), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func (e *scriptEnv) uploadDump(t *testing.T) {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := filterDump(strings.NewReader(sampleDump), gz); err != nil {
		t.Fatal(err)
	}
	gz.Close()
	e.upload(t, "dump.sql.gz", buf.Bytes())
	e.plan.hasDump = true
}

func (e *scriptEnv) uploadFiles(t *testing.T, items []tarItem) {
	t.Helper()
	e.upload(t, "files.tar.gz", tarGz(t, items))
	e.plan.hasFiles = true
}

func (e *scriptEnv) run(t *testing.T) error {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command("bash", "-c", restoreScript(e.plan))
	cmd.Stdout, cmd.Stderr = io.Discard, &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w: %s", err, stderr.String())
	}
	return nil
}

func (e *scriptEnv) calls(t *testing.T) string {
	t.Helper()
	data, _ := os.ReadFile(e.log)
	return string(data)
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Errorf("reading %s: %v", name, err)
	}
	return string(data)
}

// Not parallel: each case sets PATH for its stand-ins.
func TestRestoreScript_RestoresBoth(t *testing.T) {
	for _, separate := range []bool{false, true} {
		t.Run(map[bool]string{false: "avatars in the public folder", true: "avatars in LOCAL_IMAGE_DIR"}[separate], func(t *testing.T) {
			e := newScriptEnv(t, separate, false)
			e.uploadDump(t)
			e.uploadFiles(t, scriptArchive)

			if err := e.run(t); err != nil {
				t.Fatalf("script failed: %v\ncalls:\n%s", err, e.calls(t))
			}

			loaded := readFile(t, filepath.Join(e.root, "loaded.sql"))
			if !strings.Contains(loaded, "INSERT INTO `global_settings`") || strings.Contains(loaded, "DEFINER=") {
				t.Errorf("loaded SQL:\n%s", loaded)
			}
			calls := e.calls(t)
			for _, want := range []string{
				"systemctl stop cuento-backend",
				"DELETE FROM sonic_ingest_cursor; DELETE FROM qdrant_ingest_cursor;",
				"SET setting_value = 'forum.example.com' WHERE setting_name = 'domain'",
				"ALTER DATABASE COLLATE utf8mb4_general_ci",
				"chown -R www-data:www-data " + e.public + " " + e.avatars,
				"systemctl start cuento-backend",
			} {
				if !strings.Contains(calls, want) {
					t.Errorf("missing %q in calls:\n%s", want, calls)
				}
			}
			if strings.Index(calls, "stop cuento-backend") > strings.Index(calls, "start cuento-backend") {
				t.Error("the backend was started before it was stopped")
			}

			for name, body := range map[string]string{
				"main_style.css": "main", "main_style_2026-01-15_14-30-00.css": "old main", "favicon.ico": "icon",
				"assets/bg.png": "png", "reactions/heart.png": "heart",
				"assets/kept.png": "assets/kept.png", "index.html": "index.html",
			} {
				if got := readFile(t, filepath.Join(e.public, name)); got != body {
					t.Errorf("%s = %q, want %q", name, got, body)
				}
			}
			if got := readFile(t, filepath.Join(e.avatars, "user", "2.jpg")); got != "avatar" {
				t.Errorf("avatar = %q", got)
			}
			for _, mac := range []string{".DS_Store", "assets/.DS_Store"} {
				if _, err := os.Stat(filepath.Join(e.public, mac)); err == nil {
					t.Errorf("macOS metadata %s was copied", mac)
				}
			}
			if _, err := os.Stat(e.dir); !os.IsNotExist(err) {
				t.Errorf("upload folder kept: %v", err)
			}
		})
	}
}

func TestRestoreScript_FilesOnlyLeavesTheDatabase(t *testing.T) {
	e := newScriptEnv(t, false, false)
	e.uploadFiles(t, scriptArchive)
	if err := e.run(t); err != nil {
		t.Fatalf("script failed: %v", err)
	}
	if strings.Contains(e.calls(t), "mysql") {
		t.Errorf("the database was touched:\n%s", e.calls(t))
	}
	if got := readFile(t, filepath.Join(e.public, "main_style.css")); got != "main" {
		t.Errorf("main_style.css = %q", got)
	}
}

func TestRestoreScript_FailedLoadRestartsAndCleansUp(t *testing.T) {
	e := newScriptEnv(t, false, true)
	e.uploadDump(t)
	e.uploadFiles(t, scriptArchive)

	if err := e.run(t); err == nil {
		t.Fatal("script succeeded although mysql failed")
	}
	calls := e.calls(t)
	if !strings.Contains(calls, "systemctl start cuento-backend") {
		t.Errorf("backend not started again:\n%s", calls)
	}
	if strings.Contains(calls, "DELETE FROM sonic_ingest_cursor") {
		t.Error("kept going after the load failed")
	}
	if _, err := os.Stat(filepath.Join(e.public, "main_style.css")); err == nil {
		t.Error("files were copied after the load failed")
	}
	if _, err := os.Stat(e.dir); !os.IsNotExist(err) {
		t.Errorf("upload folder kept: %v", err)
	}
}

func TestRestoreScript_BrokenUploadKeepsTheForumOnline(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T, e *scriptEnv)
	}{
		{"truncated dump", func(t *testing.T, e *scriptEnv) {
			e.uploadDump(t)
			data, _ := os.ReadFile(filepath.Join(e.dir, "dump.sql.gz"))
			e.upload(t, "dump.sql.gz", data[:len(data)/2])
		}},
		{"truncated files archive", func(t *testing.T, e *scriptEnv) {
			e.uploadFiles(t, scriptArchive)
			data, _ := os.ReadFile(filepath.Join(e.dir, "files.tar.gz"))
			e.upload(t, "files.tar.gz", data[:len(data)/2])
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newScriptEnv(t, false, false)
			tt.setup(t, e)
			if err := e.run(t); err == nil {
				t.Fatal("script succeeded with a broken upload")
			}
			if strings.Contains(e.calls(t), "systemctl stop") {
				t.Errorf("the backend was stopped:\n%s", e.calls(t))
			}
			if _, err := os.Stat(e.dir); !os.IsNotExist(err) {
				t.Errorf("upload folder kept: %v", err)
			}
		})
	}
}

func TestRestoreScript_UnsafeDomainIsNotWritten(t *testing.T) {
	t.Parallel()
	script := restoreScript(restorePlan{dir: "/tmp/x", hasDump: true, domain: "x'; DROP TABLE users; --"})
	if strings.Contains(script, "DROP TABLE") {
		t.Error("an unsafe domain went into the SQL")
	}
}
