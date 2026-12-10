package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestFilesLayoutFromUnit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		unit       string
		wantPublic string
		wantAvatar string
	}{
		{"defaults", "[Service]\nWorkingDirectory=/var/www/backend\n", "/var/www/frontend", "/var/www/frontend/avatars"},
		{"no working directory", "[Service]\n", "/frontend", "/frontend/avatars"},
		{"public dir only", "WorkingDirectory=/var/www/backend\nEnvironment=\"PUBLIC_DIR=/srv/public\"\n", "/srv/public", "/srv/public/avatars"},
		{"both dirs", "Environment=\"PUBLIC_DIR=/srv/public\"\nEnvironment=\"LOCAL_IMAGE_DIR=/data/img\"\n", "/srv/public", "/data/img"},
		{"unquoted and trailing slashes", "Environment=PUBLIC_DIR=/srv/public/\nEnvironment=LOCAL_IMAGE_DIR=/data/img/\n", "/srv/public", "/data/img"},
		{"relative dirs", "WorkingDirectory=/opt/cuento/backend\nEnvironment=\"PUBLIC_DIR=../web\"\nEnvironment=\"LOCAL_IMAGE_DIR=images\"\n", "/opt/cuento/web", "/opt/cuento/backend/images"},
		{"other variables ignored", "Environment=\"DB_NAME=cuento\"\nEnvironment=\"PUBLIC_DIR=\"\nWorkingDirectory=/var/www/backend\n", "/var/www/frontend", "/var/www/frontend/avatars"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := filesLayoutFromUnit(tt.unit)
			if got.publicDir != tt.wantPublic || got.avatarDir != tt.wantAvatar {
				t.Errorf("expected %s + %s, got %s + %s", tt.wantPublic, tt.wantAvatar, got.publicDir, got.avatarDir)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"/var/www", "'/var/www'"},
		{"/my dir", "'/my dir'"},
		{"it's", `'it'\''s'`},
	}
	for _, tt := range tests {
		if got := shellQuote(tt.in); got != tt.want {
			t.Errorf("shellQuote(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestFilesArchiveName(t *testing.T) {
	t.Parallel()
	got := filesArchiveName("cruce", time.Date(2026, 12, 9, 17, 4, 5, 0, time.UTC))
	if got != "cruce-files-2026-12-09-17-04-05.tar.gz" {
		t.Errorf("unexpected name %s", got)
	}
}

// makeArchive builds a .tar.gz with the given regular files and directories (names ending in /).
func makeArchive(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		h := &tar.Header{Name: name, Mode: 0644, Size: int64(len(body)), Typeflag: tar.TypeReg}
		if strings.HasSuffix(name, "/") {
			h = &tar.Header{Name: name, Mode: 0755, Typeflag: tar.TypeDir}
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSummarizeArchive_Counts(t *testing.T) {
	t.Parallel()
	data := makeArchive(t, map[string]string{
		"main_style.css":   "body{}",
		"favicon.ico":      "ico",
		"assets/":          "",
		"assets/a.png":     "12345",
		"assets/x/b.png":   "1",
		"./avatars/1.webp": "22",
	})
	s, err := summarizeArchive(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if s.files != 5 || s.bytes != 6+3+5+1+2 {
		t.Errorf("expected 5 files / 17 bytes, got %d / %d", s.files, s.bytes)
	}
	want := map[string]int{".": 2, "assets": 2, "avatars": 1}
	for k, v := range want {
		if s.byFolder[k] != v {
			t.Errorf("folder %s: expected %d, got %d", k, v, s.byFolder[k])
		}
	}
	if len(s.byFolder) != len(want) {
		t.Errorf("unexpected folders %v", s.byFolder)
	}
}

func TestSummarizeArchive_Empty(t *testing.T) {
	t.Parallel()
	s, err := summarizeArchive(bytes.NewReader(makeArchive(t, nil)))
	if err != nil || s.files != 0 {
		t.Errorf("expected an empty summary, got %+v, %v", s, err)
	}
}

func TestSummarizeArchive_Corrupt(t *testing.T) {
	t.Parallel()
	full := makeArchive(t, map[string]string{"assets/a.png": strings.Repeat("x", 100000)})
	tests := []struct {
		name string
		data []byte
	}{
		{"not gzip", []byte("<html>error</html>")},
		{"truncated", full[:len(full)/2]},
		{"nothing", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := summarizeArchive(bytes.NewReader(tt.data)); err == nil {
				t.Error("expected an error")
			}
		})
	}
}

// runFilesScript runs the generated script with GNU tar, as on the server.
func runFilesScript(t *testing.T, l filesLayout) ([]byte, error) {
	t.Helper()
	out, err := exec.Command("tar", "--version").Output()
	if err != nil || !strings.Contains(string(out), "GNU tar") {
		t.Skip("GNU tar not available")
	}
	var stdout bytes.Buffer
	cmd := exec.Command("bash", "-c", downloadFilesScript(l))
	cmd.Stdout = &stdout
	err = cmd.Run()
	return stdout.Bytes(), err
}

func writeFiles(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, n := range names {
		p := filepath.Join(root, n)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(n), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func archiveNames(t *testing.T, data []byte) []string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var names []string
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		if h.Typeflag == tar.TypeReg {
			names = append(names, h.Name)
		}
	}
	sort.Strings(names)
	return names
}

func TestDownloadFilesScript_Layouts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		public    []string
		avatarDir string // relative to the temp root; "" = inside the public folder
		avatars   []string
		want      []string
	}{
		{
			name:   "everything in the public folder, build files left out",
			public: []string{"main_style.css", "main_style_2.css", "custom_style.css", "favicon.ico", "index.html", "main-abc.js", "assets/a.png", "reactions/r.gif", "avatars/1.webp"},
			want:   []string{"assets/a.png", "avatars/1.webp", "custom_style.css", "favicon.ico", "main_style.css", "main_style_2.css", "reactions/r.gif"},
		},
		{
			name:   "missing items skipped",
			public: []string{"favicon.ico", "index.html"},
			want:   []string{"favicon.ico"},
		},
		{
			name:      "avatars elsewhere stored under avatars/",
			public:    []string{"main_style.css", "assets/a.png"},
			avatarDir: "data/my img",
			avatars:   []string{"1.webp", "sub/2.webp"},
			want:      []string{"assets/a.png", "avatars/1.webp", "avatars/sub/2.webp", "main_style.css"},
		},
		{
			name:      "avatars folder named like a forum folder",
			public:    []string{"assets/a.png"},
			avatarDir: "elsewhere/assets",
			avatars:   []string{"1.webp"},
			want:      []string{"assets/a.png", "avatars/1.webp"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			l := filesLayout{publicDir: filepath.Join(root, "public dir")}
			l.avatarDir = filepath.Join(l.publicDir, "avatars")
			if tt.avatarDir != "" {
				l.avatarDir = filepath.Join(root, tt.avatarDir)
			}
			writeFiles(t, l.publicDir, tt.public...)
			writeFiles(t, l.avatarDir, tt.avatars...)

			data, err := runFilesScript(t, l)
			if err != nil {
				t.Fatalf("script failed: %v", err)
			}
			got := archiveNames(t, data)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("expected %v, got %v", tt.want, got)
			}
		})
	}
}

func TestDownloadFilesScript_Failures(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	tests := []struct {
		name   string
		layout filesLayout
	}{
		{"no uploaded files", filesLayout{publicDir: root, avatarDir: filepath.Join(root, "avatars")}},
		{"public folder missing", filesLayout{publicDir: filepath.Join(root, "nope"), avatarDir: filepath.Join(root, "nope/avatars")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := runFilesScript(t, tt.layout); err == nil {
				t.Error("expected the script to fail")
			}
		})
	}
}
