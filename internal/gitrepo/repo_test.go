package gitrepo

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestGitRepo_CommitLogDiffAndArchive(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()

	_, err := CommitRelease(ctx, dir, 1, "Initial tracker", map[string][]byte{
		"main.go": []byte("package main\nfunc main() { println(\"v1\") }\n"),
	})
	if err != nil {
		t.Fatalf("commit v1: %v", err)
	}

	_, err = CommitRelease(ctx, dir, 2, "Add budget summary", map[string][]byte{
		"main.go": []byte("package main\nfunc main() { println(\"v2 budget\") }\n"),
	})
	if err != nil {
		t.Fatalf("commit v2: %v", err)
	}

	commits, err := Log(ctx, dir, 10)
	if err != nil {
		t.Fatalf("log: %v", err)
	}
	if len(commits) != 2 {
		t.Fatalf("expected 2 commits, got %d", len(commits))
	}
	if commits[0].Tag != "v2" || commits[1].Tag != "v1" {
		t.Fatalf("unexpected tags: %+v", commits)
	}

	diff, err := Diff(ctx, dir, "v1", "v2")
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	if !strings.Contains(diff, `-func main() { println("v1") }`) || !strings.Contains(diff, `+func main() { println("v2 budget") }`) {
		t.Fatalf("unexpected diff:\n%s", diff)
	}

	var zipBuf bytes.Buffer
	if err := ArchiveZip(ctx, dir, "tokyo-trip", &zipBuf); err != nil {
		t.Fatalf("archive zip: %v", err)
	}
	if zipBuf.Len() < 50 {
		t.Fatalf("expected non-empty zip archive, got %d bytes", zipBuf.Len())
	}
}
