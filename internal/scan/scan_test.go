package scan

import (
	"os"
	"path/filepath"
	"testing"
)

func mk(t *testing.T, parts ...string) string {
	t.Helper()
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindsReposAndSkipsNoise(t *testing.T) {
	root := t.TempDir()
	mk(t, root, "a", ".git")
	mk(t, root, "group", "b", ".git")
	mk(t, root, "a", "node_modules", "dep", ".git")      // vendored, skipped
	mk(t, root, ".hidden", "c", ".git")                  // hidden folder, skipped
	mk(t, root, "deep", "1", "2", "3", "4", "d", ".git") // deeper than maxDepth 3
	wt := mk(t, root, "worktree")
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: elsewhere"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Find([]string{root}, 3)
	want := []string{filepath.Join(root, "a"), filepath.Join(root, "group", "b"), wt}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

func TestRootThatIsARepo(t *testing.T) {
	root := t.TempDir()
	mk(t, root, ".git")
	if got := Find([]string{root, root}, 2); len(got) != 1 || got[0] != root {
		t.Fatalf("got %v", got)
	}
}
