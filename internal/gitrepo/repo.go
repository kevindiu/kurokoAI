package gitrepo

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Commit describes one Git commit in a topic's embedded repository.
type Commit struct {
	Hash      string `json:"hash"`
	ShortHash string `json:"short_hash"`
	Tag       string `json:"tag,omitempty"`
	Message   string `json:"message"`
	Date      string `json:"date"`
}

// EnsureInit initializes a lightweight local Git repository for a Topic App on branch `main`.
func EnsureInit(ctx context.Context, repoDir string) error {
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err == nil {
		return nil
	}
	if _, err := runGit(ctx, repoDir, "init", "-b", "main"); err != nil {
		// Fallback for older git without -b
		if _, err2 := runGit(ctx, repoDir, "init"); err2 != nil {
			return err2
		}
		_, _ = runGit(ctx, repoDir, "checkout", "-B", "main")
	}
	_, _ = runGit(ctx, repoDir, "config", "user.name", "kurokoAI")
	_, _ = runGit(ctx, repoDir, "config", "user.email", "bot@kuroko.local")
	return nil
}

// CommitRelease commits verified Topic App source files onto branch `main` and tags it `v<version>`.
// Internally uses a temporary branch (`build/v<version>`) and fast-forward merges into `main`.
func CommitRelease(ctx context.Context, repoDir string, version int, message string, files map[string][]byte) (string, error) {
	if err := EnsureInit(ctx, repoDir); err != nil {
		return "", err
	}

	// Ensure we start from main if any commits already exist
	hasHead := false
	if _, err := runGit(ctx, repoDir, "rev-parse", "--verify", "HEAD"); err == nil {
		hasHead = true
		_, _ = runGit(ctx, repoDir, "checkout", "main")
	}

	tmpBranch := fmt.Sprintf("build/v%d", version)
	if hasHead {
		_, _ = runGit(ctx, repoDir, "branch", "-D", tmpBranch)
		if _, err := runGit(ctx, repoDir, "checkout", "-b", tmpBranch); err != nil {
			return "", fmt.Errorf("git checkout branch: %w", err)
		}
	}

	for name, data := range files {
		full := filepath.Join(repoDir, filepath.Clean(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(full, data, 0o644); err != nil {
			return "", err
		}
	}

	if _, err := runGit(ctx, repoDir, "add", "-A"); err != nil {
		return "", fmt.Errorf("git add: %w", err)
	}

	if message == "" {
		message = fmt.Sprintf("Release v%d", version)
	}
	commitMsg := fmt.Sprintf("v%d: %s", version, message)
	if _, err := runGit(ctx, repoDir, "commit", "--allow-empty", "-m", commitMsg); err != nil {
		return "", fmt.Errorf("git commit: %w", err)
	}

	if hasHead {
		if _, err := runGit(ctx, repoDir, "checkout", "main"); err != nil {
			return "", err
		}
		if _, err := runGit(ctx, repoDir, "merge", "--ff-only", tmpBranch); err != nil {
			return "", fmt.Errorf("git merge ff-only: %w", err)
		}
		_, _ = runGit(ctx, repoDir, "branch", "-D", tmpBranch)
	}

	tagName := fmt.Sprintf("v%d", version)
	_, _ = runGit(ctx, repoDir, "tag", "-f", tagName)

	hash, err := runGit(ctx, repoDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(hash), nil
}

// Log returns recent commits with their associated version tags.
func Log(ctx context.Context, repoDir string, limit int) ([]Commit, error) {
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return []Commit{}, nil
	}
	if limit <= 0 {
		limit = 30
	}
	// Format: hash<TAB>short<TAB>decorations<TAB>date<TAB>subject
	out, err := runGit(ctx, repoDir, "log", fmt.Sprintf("-n%d", limit), "--pretty=format:%H\t%h\t%D\t%cI\t%s")
	if err != nil {
		return []Commit{}, nil
	}
	var commits []Commit
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) < 5 {
			continue
		}
		tag := extractTag(parts[2])
		commits = append(commits, Commit{
			Hash:      parts[0],
			ShortHash: parts[1],
			Tag:       tag,
			Date:      parts[3],
			Message:   parts[4],
		})
	}
	if commits == nil {
		commits = []Commit{}
	}
	return commits, nil
}

// Diff returns the unified diff between two refs (commits/tags), or between a single ref and its parent.
func Diff(ctx context.Context, repoDir, fromRef, toRef string) (string, error) {
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return "", fmt.Errorf("no git repository for this topic yet")
	}
	if toRef == "" {
		toRef = "HEAD"
	}
	if fromRef == "" {
		// Compare toRef against its parent (or show initial commit diff)
		out, err := runGit(ctx, repoDir, "show", "--format=", "--patch", toRef, "--", "main.go")
		if err != nil {
			return runGit(ctx, repoDir, "show", "--format=", "--patch", toRef)
		}
		return out, nil
	}
	out, err := runGit(ctx, repoDir, "diff", fromRef, toRef, "--", "main.go")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(out) == "" {
		return runGit(ctx, repoDir, "diff", fromRef, toRef)
	}
	return out, nil
}

// ArchiveZip writes a clean zip archive of the topic's Git HEAD directly to w.
func ArchiveZip(ctx context.Context, repoDir, prefix string, w io.Writer) error {
	if _, err := os.Stat(filepath.Join(repoDir, ".git")); err != nil {
		return fmt.Errorf("no git repository for this topic yet")
	}
	cmd := exec.CommandContext(ctx, "git", "archive", "--format=zip", "--prefix="+prefix+"/", "HEAD")
	cmd.Dir = repoDir
	cmd.Stdout = w
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git archive: %w (%s)", err, stderr.String())
	}
	return nil
}

func extractTag(decorations string) string {
	for _, part := range strings.Split(decorations, ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "tag: ") {
			return strings.TrimPrefix(part, "tag: ")
		}
	}
	return ""
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
