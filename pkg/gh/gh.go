package gh

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/kate-makarova/cuento-cli/pkg/cli"
)

// ─── gh tool ──────────────────────────────────────────────────────────────────

func Installed() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

func Install() error {
	switch runtime.GOOS {
	case "darwin":
		return cli.RunLocal("brew", "install", "gh")
	case "linux":
		cmd := exec.Command("bash", "-c", `
curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg \
  | sudo dd of=/usr/share/keyrings/githubcli-archive-keyring.gpg
sudo chmod go+r /usr/share/keyrings/githubcli-archive-keyring.gpg
echo "deb [arch=$(dpkg --print-architecture) signed-by=/usr/share/keyrings/githubcli-archive-keyring.gpg] \
  https://cli.github.com/packages stable main" \
  | sudo tee /etc/apt/sources.list.d/github-cli.list
sudo apt-get update && sudo apt-get install -y gh
`)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	case "windows":
		return fmt.Errorf("please install gh from https://cli.github.com and re-run this installer")
	default:
		return fmt.Errorf("unsupported OS %s — install gh manually", runtime.GOOS)
	}
}

func API(endpoint string, extraArgs ...string) (map[string]any, error) {
	args := append([]string{"api", endpoint}, extraArgs...)
	out, err := exec.Command("gh", args...).Output()
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if err := json.Unmarshal(out, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func Fork(upstream, forkName string) error {
	return cli.RunLocal("gh", "repo", "fork", upstream, "--fork-name", forkName, "--clone=false")
}

func SetSecret(repo, name string, value []byte) error {
	cmd := exec.Command("gh", "secret", "set", name, "-R", repo)
	cmd.Stdin = bytes.NewReader(value)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// UpdateFile creates or updates a file in a repo on the given branch via the GitHub API.
func UpdateFile(repo, path, branch, commitMsg, content string) error {
	var sha string
	if data, err := API(fmt.Sprintf("repos/%s/contents/%s?ref=%s", repo, path, branch)); err == nil {
		sha, _ = data["sha"].(string)
	}
	encoded := base64.StdEncoding.EncodeToString([]byte(content))
	args := []string{"api", fmt.Sprintf("repos/%s/contents/%s", repo, path),
		"-X", "PUT", "-f", "message=" + commitMsg, "-f", "content=" + encoded, "-f", "branch=" + branch}
	if sha != "" {
		args = append(args, "-f", "sha="+sha)
	}
	cmd := exec.Command("gh", args...)
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	return nil
}

// ReadFile fetches a text file from a repo at an optional ref (empty = default branch).
func ReadFile(repo, path, ref string) (string, error) {
	endpoint := fmt.Sprintf("repos/%s/contents/%s", repo, path)
	if ref != "" {
		endpoint += "?ref=" + ref
	}
	var stderr bytes.Buffer
	cmd := exec.Command("gh", "api", endpoint, "--jq", ".content")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if strings.Contains(msg, "invalid character '<'") {
			return "", fmt.Errorf("%w\nGitHub returned an HTML page instead of JSON — your token may have expired or lack the required scope. Run: gh auth login", err)
		}
		return "", fmt.Errorf("%w\n%s", err, msg)
	}
	raw := strings.ReplaceAll(strings.TrimSpace(string(out)), "\n", "")
	decoded, err := base64.StdEncoding.DecodeString(raw)
	return string(decoded), err
}

// Commit is one commit from a file's history.
type Commit struct {
	SHA  string
	Date string // committer date, RFC 3339
}

// FileCommits lists the commits on branch that changed path, newest first.
func FileCommits(repo, path, branch string) ([]Commit, error) {
	endpoint := fmt.Sprintf("repos/%s/commits?sha=%s&path=%s&per_page=100",
		repo, url.QueryEscape(branch), url.QueryEscape(path))
	out, err := cli.LocalOutput("gh", "api", "--paginate", endpoint,
		"--jq", `.[] | .sha + " " + .commit.committer.date`)
	if err != nil {
		return nil, fmt.Errorf("listing commits of %s in %s: %w", path, repo, err)
	}
	var commits []Commit
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if sha, date, ok := strings.Cut(line, " "); ok {
			commits = append(commits, Commit{SHA: sha, Date: date})
		}
	}
	return commits, nil
}

func LatestCommit(repo, branch string) (string, error) {
	return cli.LocalOutput("gh", "api",
		fmt.Sprintf("repos/%s/git/ref/heads/%s", repo, branch),
		"--jq", ".object.sha",
	)
}

// MergeBase returns the SHA of the last upstream commit that has been merged into the fork branch.
// It uses GitHub's compare API to find the common ancestor between the fork and the upstream.
func MergeBase(upstreamRepo, forkRepo, branch string) (string, error) {
	forkOwner := strings.SplitN(forkRepo, "/", 2)[0]
	return cli.LocalOutput("gh", "api",
		fmt.Sprintf("repos/%s/compare/%s:%s...%s", upstreamRepo, forkOwner, branch, branch),
		"--jq", ".merge_base_commit.sha",
	)
}

// BranchExists returns true if the branch exists in the repo.
func BranchExists(repo, branch string) bool {
	_, err := LatestCommit(repo, branch)
	return err == nil
}

// CreateBranch creates branch in repo from the tip of fromBranch.
// If the branch already exists the error is silently ignored.
func CreateBranch(repo, branch, fromBranch string) error {
	sha, err := LatestCommit(repo, fromBranch)
	if err != nil {
		return fmt.Errorf("resolving %s in %s: %w", fromBranch, repo, err)
	}
	cmd := exec.Command("gh", "api",
		fmt.Sprintf("repos/%s/git/refs", repo),
		"-X", "POST",
		"-f", "ref=refs/heads/"+branch,
		"-f", "sha="+sha)
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	// 422 means the branch already exists — that's fine.
	if err != nil && !strings.Contains(stderr.String(), "422") {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// DispatchWorkflow starts a workflow_dispatch run of workflow (file name) on ref.
func DispatchWorkflow(repo, workflow, ref string) error {
	return cli.RunLocal("gh", "api",
		fmt.Sprintf("repos/%s/actions/workflows/%s/dispatches", repo, workflow),
		"-X", "POST", "-f", "ref="+ref)
}

// MergeUpstream pulls the latest upstream into a fork branch via the API.
func MergeUpstream(fork, branch string) error {
	cmd := exec.Command("gh", "api",
		fmt.Sprintf("repos/%s/merge-upstream", fork),
		"-X", "POST", "-f", "branch="+branch)
	cmd.Stdout = io.Discard
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// UpdateOnBranches updates a file on each branch that exists, skipping missing ones.
func UpdateOnBranches(repo, path, commitMsg, content string, branches []string) error {
	for _, branch := range branches {
		if !BranchExists(repo, branch) {
			fmt.Printf("   skipping branch %s (not found)\n", branch)
			continue
		}
		if err := UpdateFile(repo, path, branch, commitMsg, content); err != nil {
			return fmt.Errorf("branch %s: %w", branch, err)
		}
	}
	return nil
}

// Login checks token against the GitHub API, stores it in gh's credential store and returns the
// account's login.
func Login(token string) (string, error) {
	// Validate the token directly, bypassing any cached gh credentials.
	cmd := exec.Command("gh", "api", "user", "--jq", ".login")
	cmd.Env = append(os.Environ(), "GH_TOKEN="+token)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("token validation failed (token may be expired or lack required scopes): %w", err)
	}
	user := strings.TrimSpace(string(out))
	if user == "" {
		return "", fmt.Errorf("could not resolve GitHub username — check token scopes")
	}
	login := exec.Command("gh", "auth", "login", "--with-token")
	login.Stdin = strings.NewReader(token + "\n")
	login.Stdout = os.Stdout
	login.Stderr = os.Stderr
	if err := login.Run(); err != nil {
		return "", err
	}
	return user, nil
}
