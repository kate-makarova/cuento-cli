package server

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"golang.org/x/crypto/ssh"
)

// ─── SSH remote execution ─────────────────────────────────────────────────────

// Remote runs commands on a server over SSH.
type Remote struct {
	client   *ssh.Client
	sudoPass string
}

// Connect opens an SSH session to host:22 with password auth. sudoPass is fed to scripts that use sudo.
func Connect(host, user, pass, sudoPass string) (*Remote, error) {
	cfg := &ssh.ClientConfig{
		User:            user,
		Auth:            []ssh.AuthMethod{ssh.Password(pass)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), //nolint:gosec
	}
	client, err := ssh.Dial("tcp", net.JoinHostPort(host, "22"), cfg)
	if err != nil {
		return nil, err
	}
	return &Remote{client: client, sudoPass: sudoPass}, nil
}

// Close ends the SSH connection.
func (r *Remote) Close() error { return r.client.Close() }

func (r *Remote) Run(script string) error {
	sess, err := r.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdout = os.Stdout
	sess.Stderr = os.Stderr
	if strings.Contains(script, "sudo") {
		sess.Stdin = strings.NewReader(r.sudoPass + "\n")
		script = "sudo -S bash -s <<'SCRIPT'\n" + script + "\nSCRIPT"
	}
	return sess.Run(script)
}

func (r *Remote) RunWithInput(script, stdin string) error {
	sess, err := r.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdout = os.Stdout
	sess.Stderr = os.Stderr
	var buf bytes.Buffer
	if strings.Contains(script, "sudo") {
		buf.WriteString(r.sudoPass + "\n")
	}
	buf.WriteString(stdin)
	sess.Stdin = &buf
	return sess.Run(script)
}

func (r *Remote) RunWithOutput(script, stdin string) (string, error) {
	sess, err := r.client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	var out bytes.Buffer
	sess.Stdout = &out
	sess.Stderr = os.Stderr
	var buf bytes.Buffer
	if strings.Contains(script, "sudo") {
		buf.WriteString(r.sudoPass + "\n")
	}
	if stdin != "" {
		buf.WriteString(stdin)
	}
	if buf.Len() > 0 {
		sess.Stdin = &buf
	}
	if err := sess.Run(script); err != nil {
		return "", err
	}
	return out.String(), nil
}

// RunToWriter runs script and streams its standard output into w, for output too large to hold in memory.
func (r *Remote) RunToWriter(script string, w io.Writer) error {
	sess, err := r.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdout = w
	sess.Stderr = os.Stderr
	return sess.Run(script)
}

// Upload streams src into a new file at remotePath, readable only by the SSH user, without
// sudo: the stream may be larger than memory. A read error from src fails the upload.
func (r *Remote) Upload(src io.Reader, remotePath string) error {
	sess, err := r.client.NewSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	sess.Stdin = src
	sess.Stderr = os.Stderr
	return sess.Run("umask 077 && cat > " + ShellQuote(remotePath))
}

// ShellQuote wraps s in single quotes for a POSIX shell.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (r *Remote) WriteFile(content, remotePath string) error {
	// Step 1: write content to a temp file without sudo (no password mixing).
	tmp := "/tmp/cuento_write_tmp"
	sess, err := r.client.NewSession()
	if err != nil {
		return err
	}
	sess.Stdin = strings.NewReader(content)
	sess.Stdout = os.Stdout
	sess.Stderr = os.Stderr
	if err := sess.Run(fmt.Sprintf("cat > %s", tmp)); err != nil {
		sess.Close()
		return err
	}
	sess.Close()

	// Step 2: move into place with sudo (stdin carries only the password).
	return r.Run(fmt.Sprintf("sudo mv %s %s", tmp, remotePath))
}

// ─── Key generation ───────────────────────────────────────────────────────────

// GenerateSSHKeyPair returns a new ed25519 key as OpenSSH PEM and as an authorized_keys line.
func GenerateSSHKeyPair() (privPEM []byte, pubAuthorizedKey []byte, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return nil, nil, err
	}
	privPEM = pem.EncodeToMemory(block)
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, nil, err
	}
	return privPEM, ssh.MarshalAuthorizedKey(sshPub), nil
}
