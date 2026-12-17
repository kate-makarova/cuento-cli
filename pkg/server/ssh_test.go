package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"
)

// startTestServer runs an SSH server on localhost that executes each "exec" request with bash on
// this machine, and returns a Remote connected to it.
func startTestServer(t *testing.T) *Remote {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveTestConn(conn, cfg)
		}
	}()

	client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
		User: "test", Auth: []ssh.AuthMethod{ssh.Password("x")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec
	})
	if err != nil {
		t.Fatal(err)
	}
	r := &Remote{client: client}
	t.Cleanup(func() { r.Close() })
	return r
}

func serveTestConn(conn net.Conn, cfg *ssh.ServerConfig) {
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, chReqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go func() {
			for req := range chReqs {
				if req.Type != "exec" {
					req.Reply(false, nil)
					continue
				}
				req.Reply(true, nil)
				// The payload is a uint32 length followed by the command.
				command := string(req.Payload[4:])
				cmd := exec.Command("bash", "-c", command)
				cmd.Stdin, cmd.Stdout, cmd.Stderr = ch, ch, ch.Stderr()
				status := uint32(0)
				if err := cmd.Run(); err != nil {
					status = 1
				}
				var payload [4]byte
				binary.BigEndian.PutUint32(payload[:], status)
				ch.SendRequest("exit-status", false, payload[:])
				ch.Close()
				return
			}
		}()
	}
}

func TestUpload_StreamsALargeFile(t *testing.T) {
	r := startTestServer(t)
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<18) // 4 MiB
	dest := filepath.Join(t.TempDir(), "it's uploaded.bin")

	if err := r.Upload(bytes.NewReader(data), dest); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Errorf("uploaded %d bytes, want %d identical bytes", len(got), len(data))
	}
	info, _ := os.Stat(dest)
	if perm := info.Mode().Perm(); perm != 0600 {
		t.Errorf("mode = %v, want 0600", perm)
	}
}

func TestUpload_SourceErrorFailsTheUpload(t *testing.T) {
	r := startTestServer(t)
	src := io.MultiReader(bytes.NewReader([]byte("partial")), errReader{errors.New("disk read failed")})
	if err := r.Upload(src, filepath.Join(t.TempDir(), "x")); err == nil {
		t.Error("Upload succeeded although its source failed")
	}
}

func TestUpload_RemoteErrorFailsTheUpload(t *testing.T) {
	r := startTestServer(t)
	if err := r.Upload(bytes.NewReader([]byte("x")), filepath.Join(t.TempDir(), "missing", "x")); err == nil {
		t.Error("Upload succeeded into a missing folder")
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

func TestShellQuote(t *testing.T) {
	t.Parallel()
	tests := []struct{ in, want string }{
		{"/var/www", "'/var/www'"},
		{"/my dir", "'/my dir'"},
		{"it's", `'it'\''s'`},
	}
	for _, tt := range tests {
		if got := ShellQuote(tt.in); got != tt.want {
			t.Errorf("ShellQuote(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}
