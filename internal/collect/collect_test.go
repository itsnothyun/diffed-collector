package collect

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const salt = "test-salt-0123456789"

// gitRun runs git in dir with a fixed identity and dates, failing the test on error.
func gitRun(t *testing.T, dir string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull,
		"GIT_COMMITTER_NAME=Me", "GIT_COMMITTER_EMAIL=me@example.com",
	)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, email, date, msg string, files map[string]string) string {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, nil, "add", name)
	}
	env := []string{"GIT_AUTHOR_NAME=Someone", "GIT_AUTHOR_EMAIL=" + email, "GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}
	gitRun(t, dir, env, "commit", "-q", "--allow-empty", "-m", msg)
	return gitRun(t, dir, nil, "rev-parse", "HEAD")
}

func lines(n int) string { return strings.Repeat("x\n", n) }

// fixture builds a repo with commits on main and on a side branch, by me and by others.
func fixture(t *testing.T) (dir string, shas map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir = t.TempDir()
	gitRun(t, dir, nil, "init", "-q", "-b", "main")
	gitRun(t, dir, nil, "remote", "add", "origin", "git@github.com:Acme/Secret-Thing.git")
	shas = map[string]string{}
	shas["old"] = commit(t, dir, "me@example.com", "2025-06-01T10:00:00+00:00", "last year", map[string]string{"old.go": lines(3)})
	shas["go"] = commit(t, dir, "Me@Example.com", "2026-03-02T23:30:00+08:00", "feat", map[string]string{"main.go": lines(10), "go.sum": lines(500)})
	shas["ai"] = commit(t, dir, "me@example.com", "2026-03-03T09:00:00+08:00", "with claude\n\nCo-authored-by: Claude Opus 4 <noreply@anthropic.com>", map[string]string{"web/app.ts": lines(4)})
	shas["other"] = commit(t, dir, "colleague@example.com", "2026-03-04T09:00:00+08:00", "theirs", map[string]string{"x.py": lines(7)})
	shas["co"] = commit(t, dir, "colleague@example.com", "2026-03-05T09:00:00+08:00", "pair\n\nCo-authored-by: Me <me@work.example>", map[string]string{"y.py": lines(2)})
	gitRun(t, dir, nil, "checkout", "-q", "-b", "side")
	shas["side"] = commit(t, dir, "me@example.com", "2026-04-01T12:00:00+00:00", "on a branch", map[string]string{"side.rs": lines(5)})
	gitRun(t, dir, nil, "checkout", "-q", "main")
	return dir, shas
}

func TestCollectFromARealRepo(t *testing.T) {
	dir, shas := fixture(t)
	p, rep, err := Collect(Options{
		Year: 2026, Salt: salt, Version: "test",
		EmailHashes: []string{EmailHash(salt, "me@example.com")},
		ExtraEmails: []string{"me@work.example"},
		Repos:       []RepoInput{{Path: dir}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("warnings: %v", rep.Warnings)
	}
	byID := map[string]CommitOut{}
	for _, c := range p.Commits {
		byID[c.ID] = c
	}
	if len(p.Commits) != 4 {
		t.Fatalf("want 4 commits (go, ai, co, side), got %d", len(p.Commits))
	}
	if _, ok := byID[Hash(salt, shas["old"])]; ok {
		t.Error("last year's commit was included")
	}
	if _, ok := byID[Hash(salt, shas["other"])]; ok {
		t.Error("a colleague's commit was included")
	}
	g := byID[Hash(salt, shas["go"])]
	if g.Additions != 10 || g.Files != 2 || g.OtherBranch || g.Coauthored {
		t.Errorf("go commit: lockfile lines must be left out but the file counted: %+v", g)
	}
	if g.At != "2026-03-02T23:30:00+08:00" {
		t.Errorf("author time must keep its offset, got %s", g.At)
	}
	if a := byID[Hash(salt, shas["ai"])]; len(a.AI) != 1 || a.AI[0] != "claude" {
		t.Errorf("ai commit: %+v", a)
	}
	if c := byID[Hash(salt, shas["co"])]; !c.Coauthored {
		t.Errorf("co-authored commit not marked: %+v", c)
	}
	if s := byID[Hash(salt, shas["side"])]; !s.OtherBranch {
		t.Errorf("side-branch commit should be other_branch: %+v", s)
	}

	if len(p.Repos) != 1 || p.Repos[0].Name != nil || p.Repos[0].Host != "github" {
		t.Fatalf("repo: %+v", p.Repos)
	}
	if want := RepoKey(salt, "github.com/acme/secret-thing"); p.Repos[0].Key != want {
		t.Errorf("repo key %s, want %s", p.Repos[0].Key, want)
	}
	tot := p.Summary.Totals
	if tot.Commits != 3 || tot.OtherBranchCommits != 1 || tot.AICommits != 1 || tot.CoauthoredCommits != 1 || tot.Additions != 16 {
		t.Errorf("totals: %+v", tot)
	}
	if p.Summary.Daily["2026-03-02"] != 1 || p.Summary.HourWeek[0][23] != 1 {
		t.Errorf("the 23:30 Monday commit belongs to Monday 23h in the author's time: daily=%v", p.Summary.Daily)
	}
	if p.Summary.Languages["Go"].Additions != 10 || p.Summary.Languages["TypeScript"].Additions != 4 {
		t.Errorf("languages: %+v", p.Summary.Languages)
	}

	// Nothing identifying leaves the machine.
	raw, _ := json.Marshal(p)
	for _, leak := range []string{"Secret-Thing", "secret-thing", "Acme", "me@example.com", "colleague", "main.go", "web/app", "with claude", "feat", shas["go"], dir} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("payload leaks %q", leak)
		}
	}
	if len(rep.UnmatchedEmails) != 1 || rep.UnmatchedEmails[0].Email != "colleague@example.com" {
		t.Errorf("unmatched emails (local report only): %+v", rep.UnmatchedEmails)
	}
}

func TestOptInNameAndDedupeAcrossClones(t *testing.T) {
	dir, _ := fixture(t)
	clone := t.TempDir()
	gitRun(t, clone, nil, "clone", "-q", "--no-local", dir, ".")
	gitRun(t, clone, nil, "remote", "set-url", "origin", "https://user:tok@GitHub.com/Acme/Secret-Thing")
	p, _, err := Collect(Options{
		Year: 2026, Salt: salt, EmailHashes: []string{EmailHash(salt, "me@example.com")},
		Repos: []RepoInput{{Path: dir, ShowName: true}, {Path: clone}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Repos) != 1 {
		t.Fatalf("both clones hash to one repo, got %d", len(p.Repos))
	}
	if p.Repos[0].Name == nil || *p.Repos[0].Name != "Acme/Secret-Thing" {
		t.Errorf("opted-in name missing: %+v", p.Repos[0])
	}
	if p.Summary.Totals.Commits != 2 {
		t.Errorf("each commit counts once across clones, got %d", p.Summary.Totals.Commits)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "tok") {
		t.Error("credentials from a remote URL leaked")
	}
}

func TestParseLog(t *testing.T) {
	out := "\x1eaaa\x1fp1 p2\x1f2026-01-02T03:04:05-05:00\x1fMe\x1fme@x.io\x1fBot <bot@x>\x1dCursor Agent <cursoragent@cursor.com>\n" +
		"\n" +
		"\x1ebbb\x1fp1\x1f2026-02-02T00:00:00Z\x1fMe\x1fme@x.io\x1f\n\n" +
		"3\t1\tsrc/{old => new}/a.go\n-\t-\timg.png\n12\t0\tREADME.md\n"
	var got []RawCommit
	if err := ParseLog(strings.NewReader(out), func(c RawCommit) { got = append(got, c) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Parents != 2 || len(got[0].CoAuthors) != 2 || len(got[1].Files) != 3 {
		t.Fatalf("%+v", got)
	}
	if got[1].Files[0].Path != "src/new/a.go" || !got[1].Files[1].Binary || got[1].Files[2].Add != 12 {
		t.Errorf("files: %+v", got[1].Files)
	}
}

func TestNormalizeRemote(t *testing.T) {
	cases := map[string][3]string{
		"git@github.com:Acme/Repo.git":              {"github.com/acme/repo", "github", "Acme/Repo"},
		"https://x:y@github.com/Acme/Repo.git":      {"github.com/acme/repo", "github", "Acme/Repo"},
		"ssh://git@gitlab.example.com:2222/g/sub/r": {"gitlab.example.com/g/sub/r", "gitlab", "g/sub/r"},
		"https://dev.azure.com/org/proj/_git/repo":  {"dev.azure.com/org/proj/_git/repo", "azure", "org/proj/_git/repo"},
		"git@bitbucket.org:team/thing.git":          {"bitbucket.org/team/thing", "bitbucket", "team/thing"},
		"/srv/git/thing.git":                        {"local/srv/git/thing", "other", "git/thing"},
	}
	for in, want := range cases {
		n, h, name := NormalizeRemote(in)
		if n != want[0] || h != want[1] || name != want[2] {
			t.Errorf("%s → %s %s %s, want %v", in, n, h, name, want)
		}
	}
}

func TestLanguageAndGenerated(t *testing.T) {
	for p, want := range map[string]string{"a/b.go": "Go", "X.TSX": "TypeScript", "Dockerfile": "Dockerfile", "views/a.blade.php": "Blade", "Makefile": "Makefile", "notes.xyz": ""} {
		if got := Language(p); got != want {
			t.Errorf("Language(%s) = %q, want %q", p, got, want)
		}
	}
	for p, want := range map[string]bool{"package-lock.json": true, "web/node_modules/x.js": true, "vendor/a.php": true, "app.min.js": true, "src/vendors.ts": false, "main.go": false} {
		if got := Generated(p); got != want {
			t.Errorf("Generated(%s) = %v", p, got)
		}
	}
}

func TestAITool(t *testing.T) {
	cases := map[[2]string]string{
		{"Claude Opus 4.5", "noreply@anthropic.com"}:              "claude",
		{"Claude", "claude@family.example"}:                       "",
		{"Cursor Agent", "cursoragent@cursor.com"}:                "cursor",
		{"Copilot", "198982749+Copilot@users.noreply.github.com"}: "copilot",
		{"Jane Doe", "jane@example.com"}:                          "",
	}
	for in, want := range cases {
		if got := AITool(in[0], in[1]); got != want {
			t.Errorf("AITool(%v) = %q, want %q", in, got, want)
		}
	}
}

// The server's table is the source of truth; this copy must not drift.
func TestAIToolsMatchServer(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "web", "app", "Wrapped", "AiCoAuthors.php"))
	if err != nil {
		t.Skip("server source not found:", err)
	}
	row := regexp.MustCompile(`'(\w+)' => \['[^']*', '/(.*?)/', '/(.*?)/', (null|'/(.*?)/')\]`)
	var php []aiTool
	for _, m := range row.FindAllStringSubmatch(string(src), -1) {
		php = append(php, aiTool{m[1], m[2], m[3], m[5]})
	}
	if len(php) != len(aiTools) {
		t.Fatalf("server has %d tools, collector has %d", len(php), len(aiTools))
	}
	for i := range php {
		if php[i] != aiTools[i] {
			t.Errorf("tool %d differs:\n server    %+v\n collector %+v", i, php[i], aiTools[i])
		}
	}
}

func TestHashMatchesServer(t *testing.T) {
	// php -r "echo hash_hmac('sha256', '0123456789abcdef0123456789abcdef01234567', 'salt-from-server');"
	want := "450d63ac040d43b3d1e3c2ecec46a235f998d7d517ad774482acdcf620e60539"
	if got := Hash("salt-from-server", "0123456789abcdef0123456789abcdef01234567"); got != want {
		t.Fatalf("Hash = %s, want %s (User::hashId)", got, want)
	}
}

func TestSplit(t *testing.T) {
	p := Payload{Commits: make([]CommitOut, 9), Summary: Summary{Totals: Totals{Commits: 9}}}
	parts := Split(p, 4)
	if len(parts) != 3 || len(parts[2].Commits) != 1 || parts[1].Summary.Totals.Commits != 0 || parts[0].Summary.Totals.Commits != 9 {
		t.Fatalf("%+v", parts)
	}
}
