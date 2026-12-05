package collect

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// RawCommit is one commit as read from git log. It lives only in memory.
type RawCommit struct {
	Hash        string
	Parents     int
	AuthoredAt  time.Time
	AuthorName  string
	AuthorEmail string
	CoAuthors   []string // raw Co-authored-by values, "Name <email>"
	Files       []FileStat
}

// FileStat is one numstat line. The path is used for the language and dropped.
type FileStat struct {
	Path     string
	Add, Del int
	Binary   bool
}

const (
	recSep   = "\x1e"
	fieldSep = "\x1f"
	listSep  = "\x1d"
)

// logFormat: hash, parents, author date (strict ISO, keeps the offset), author name, author email, co-author trailers.
const logFormat = "%x1e%H%x1f%P%x1f%aI%x1f%an%x1f%ae%x1f%(trailers:key=Co-authored-by,valueonly,separator=%x1d)"

func git(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "core.quotepath=off", "-c", "log.showSignature=false"}, args...)...)
	return cmd
}

func gitOut(dir string, args ...string) (string, error) {
	var out, errb bytes.Buffer
	cmd := git(dir, args...)
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// since is a little before the year starts: git filters by committer date, the collector then keeps
// commits whose author date falls in the year (with a day of slack for time zones; the server
// decides the final day in the user's own time zone).
func sinceArg(year int) string {
	return fmt.Sprintf("--since=%d-12-30T00:00:00Z", year-1)
}

// ReadLog streams `git log --all --numstat` for one repo and calls fn for each commit.
func ReadLog(dir string, year int, fn func(RawCommit)) error {
	cmd := git(dir, "log", "--all", sinceArg(year), "--format="+logFormat, "--numstat", "-M", "--no-color")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Start(); err != nil {
		return err
	}
	perr := ParseLog(stdout, fn)
	werr := cmd.Wait()
	if perr != nil {
		return perr
	}
	if werr != nil {
		msg := strings.TrimSpace(errb.String())
		// An empty repo (no commits yet) is not an error.
		if strings.Contains(msg, "does not have any commits") || strings.Contains(msg, "bad default revision") {
			return nil
		}
		return fmt.Errorf("git log: %v: %s", werr, msg)
	}
	return nil
}

// ParseLog parses the output of ReadLog's git command.
func ParseLog(r io.Reader, fn func(RawCommit)) error {
	br := bufio.NewReaderSize(r, 1<<16)
	var cur *RawCommit
	flush := func() {
		if cur != nil {
			fn(*cur)
			cur = nil
		}
	}
	for {
		line, err := br.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line != "" {
			if strings.HasPrefix(line, recSep) {
				flush()
				c, perr := parseHeader(line[1:])
				if perr != nil {
					return perr
				}
				cur = &c
			} else if cur != nil {
				if fs, ok := parseNumstat(line); ok {
					cur.Files = append(cur.Files, fs)
				}
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	flush()
	return nil
}

func parseHeader(h string) (RawCommit, error) {
	f := strings.Split(h, fieldSep)
	if len(f) < 6 {
		return RawCommit{}, fmt.Errorf("unexpected git log header (%d fields)", len(f))
	}
	at, err := time.Parse(time.RFC3339, f[2])
	if err != nil {
		return RawCommit{}, fmt.Errorf("bad author date %q: %v", f[2], err)
	}
	c := RawCommit{Hash: f[0], AuthoredAt: at, AuthorName: f[3], AuthorEmail: f[4]}
	if p := strings.TrimSpace(f[1]); p != "" {
		c.Parents = len(strings.Fields(p))
	}
	for _, v := range strings.Split(strings.Join(f[5:], fieldSep), listSep) {
		if v = strings.TrimSpace(v); v != "" {
			c.CoAuthors = append(c.CoAuthors, v)
		}
	}
	return c, nil
}

func parseNumstat(line string) (FileStat, bool) {
	parts := strings.SplitN(line, "\t", 3)
	if len(parts) != 3 {
		return FileStat{}, false
	}
	fs := FileStat{Path: RenamedPath(parts[2])}
	if parts[0] == "-" && parts[1] == "-" {
		fs.Binary = true
		return fs, true
	}
	a, err1 := strconv.Atoi(parts[0])
	d, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil {
		return FileStat{}, false
	}
	fs.Add, fs.Del = a, d
	return fs, true
}

// DefaultBranchCommits returns the hashes reachable from the default branch in the window.
// ok is false when the default branch cannot be found; every commit then counts as default.
func DefaultBranchCommits(dir string, year int) (set map[string]bool, ok bool) {
	ref := "HEAD"
	if r, err := gitOut(dir, "symbolic-ref", "-q", "refs/remotes/origin/HEAD"); err == nil && r != "" {
		ref = r
	}
	out, err := gitOut(dir, "rev-list", sinceArg(year), ref)
	if err != nil {
		return nil, false
	}
	set = map[string]bool{}
	for _, h := range strings.Fields(out) {
		set[h] = true
	}
	return set, true
}

// IsShallow reports a shallow clone (its history is cut short, so counts will be low).
func IsShallow(dir string) bool {
	out, err := gitOut(dir, "rev-parse", "--is-shallow-repository")
	return err == nil && out == "true"
}

// RemoteURL returns origin's URL, else the first remote's, else "".
func RemoteURL(dir string) string {
	if u, err := gitOut(dir, "config", "--get", "remote.origin.url"); err == nil && u != "" {
		return u
	}
	if names, err := gitOut(dir, "remote"); err == nil {
		for _, n := range strings.Fields(names) {
			if u, err := gitOut(dir, "config", "--get", "remote."+n+".url"); err == nil && u != "" {
				return u
			}
		}
	}
	return ""
}

// NormalizeRemote turns any clone URL into "host/owner/repo" (lowercase, no credentials,
// no scheme, no .git) so the same repo hashes the same on every machine. It also returns
// the host type and the display name "owner/repo" in its original case.
func NormalizeRemote(raw string) (norm, host, name string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", ""
	}
	var h, p string
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil {
			h, p = u.Hostname(), u.Path
		}
	} else if i := strings.Index(s, ":"); i > 0 && !strings.Contains(s[:i], "/") {
		// scp-like: git@github.com:owner/repo.git
		h = s[:i]
		if at := strings.LastIndex(h, "@"); at >= 0 {
			h = h[at+1:]
		}
		p = s[i+1:]
	} else {
		p = s // a local path remote
	}
	p = strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")
	p = strings.TrimSuffix(p, ".git")
	h = strings.ToLower(h)
	name = p
	if h == "" {
		return "local/" + strings.ToLower(p), "other", lastSegments(p, 2)
	}
	return h + "/" + strings.ToLower(p), HostType(h), name
}

func lastSegments(p string, n int) string {
	parts := strings.Split(p, "/")
	if len(parts) > n {
		parts = parts[len(parts)-n:]
	}
	return strings.Join(parts, "/")
}

// HostType buckets a git host.
func HostType(h string) string {
	switch {
	case strings.Contains(h, "github"):
		return "github"
	case strings.Contains(h, "gitlab"):
		return "gitlab"
	case strings.Contains(h, "bitbucket"):
		return "bitbucket"
	case strings.Contains(h, "dev.azure.com"), strings.Contains(h, "visualstudio.com"):
		return "azure"
	}
	return "other"
}
