// Package scan finds git repositories under folders the user names.
package scan

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Folders that never hold your own repos, or are too big to walk.
var skip = map[string]bool{
	"node_modules": true, "vendor": true, "bower_components": true, ".venv": true, "venv": true,
	"__pycache__": true, "target": true, "dist": true, "build": true, ".cache": true,
	"Library": true, "AppData": true, "$RECYCLE.BIN": true, "System Volume Information": true,
	"Pods": true, ".gradle": true, ".m2": true, ".cargo": true, ".rustup": true, "go": true,
}

// DefaultRoots are the usual code folders under the home directory that exist on this machine.
func DefaultRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var out []string
	for _, d := range []string{"code", "Code", "projects", "Projects", "src", "work", "dev", "repos", "git", "GitHub", "Developer", "workspace", "Workspace"} {
		p := filepath.Join(home, d)
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			out = append(out, p)
		}
	}
	return dedupe(out)
}

// Find returns every git work tree under roots, at most maxDepth folders deep.
// It looks for a `.git` entry (a folder, or a file for worktrees and submodules) and never
// reads anything inside a repo other than that entry.
func Find(roots []string, maxDepth int) []string {
	var found []string
	for _, root := range roots {
		root, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		base := strings.Count(root, string(os.PathSeparator))
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() && p != root {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.IsDir() {
				return nil
			}
			name := d.Name()
			if p != root && (skip[name] || (strings.HasPrefix(name, ".") && name != ".git")) {
				return filepath.SkipDir
			}
			if name == ".git" {
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil {
				found = append(found, p)
			}
			if strings.Count(p, string(os.PathSeparator))-base >= maxDepth {
				return filepath.SkipDir
			}
			return nil
		})
	}
	return dedupe(found)
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range in {
		k := strings.ToLower(filepath.Clean(p))
		if !seen[k] {
			seen[k] = true
			out = append(out, filepath.Clean(p))
		}
	}
	sort.Strings(out)
	return out
}
