package collect

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// SchemaVersion of the upload payload. The server rejects versions it does not know.
const SchemaVersion = 1

// RepoInput is one local repo to read.
type RepoInput struct {
	Path     string
	ShowName bool // the user opted in to sending this repo's name
}

// Options for one collection run.
type Options struct {
	Year        int
	Salt        string   // the account's hashing salt, from the server at login
	EmailHashes []string // salted hashes of the account's verified emails, from the server
	ExtraEmails []string // plain emails the user added locally; hashed here, never sent
	Repos       []RepoInput
	Version     string
	Progress    func(done, total int, repo string)
}

// Payload is exactly what `diffed push` uploads, and what `diffed preview` prints.
type Payload struct {
	Schema    int         `json:"schema"`
	Collector string      `json:"collector"`
	Year      int         `json:"year"`
	Repos     []RepoOut   `json:"repos"`
	Commits   []CommitOut `json:"commits"`
	Summary   Summary     `json:"summary"`
}

// RepoOut: a repo, as an opaque salted hash unless the user opted in to its name.
type RepoOut struct {
	Key       string              `json:"key"`
	Name      *string             `json:"name"`
	Host      string              `json:"host"`
	Commits   int                 `json:"commits"`
	Additions int                 `json:"additions"`
	Deletions int                 `json:"deletions"`
	Files     int                 `json:"files"`
	Languages map[string]LangStat `json:"languages"`
	First     string              `json:"first,omitempty"`
	Last      string              `json:"last,omitempty"`
	Shallow   bool                `json:"shallow"`
}

// CommitOut: per-commit numbers, so the server can merge without double counting.
// The id is a salted hash of the commit SHA, the same hash the GitHub sync stores.
type CommitOut struct {
	ID          string   `json:"id"`
	Repo        string   `json:"repo"`
	At          string   `json:"at"`
	Additions   int      `json:"additions"`
	Deletions   int      `json:"deletions"`
	Files       int      `json:"files"`
	Coauthored  bool     `json:"coauthored"`
	AI          []string `json:"ai,omitempty"`
	OtherBranch bool     `json:"other_branch"`
	Merge       bool     `json:"merge"`
}

// LangStat is lines and file touches for one language.
type LangStat struct {
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
	Files     int `json:"files"`
}

// Summary: the year at a glance, computed on this machine (author's local time).
type Summary struct {
	Totals    Totals              `json:"totals"`
	Daily     map[string]int      `json:"daily"`
	HourWeek  [7][24]int          `json:"hour_week"` // [Monday..Sunday][hour]
	Languages map[string]LangStat `json:"languages"`
	AITools   map[string]int      `json:"ai_tools"`
}

// Totals for the summary. Commits off the default branch are counted apart, as on the website.
type Totals struct {
	Commits            int `json:"commits"`
	OtherBranchCommits int `json:"other_branch_commits"`
	Additions          int `json:"additions"`
	Deletions          int `json:"deletions"`
	FilesChanged       int `json:"files_changed"`
	Repos              int `json:"repos"`
	CoauthoredCommits  int `json:"coauthored_commits"`
	AICommits          int `json:"ai_commits"`
}

// Report is what the user sees locally and is never uploaded.
type Report struct {
	Warnings        []string
	UnmatchedEmails []EmailCount // author emails seen that are not yours, to help you add a missing one
	Scanned         int
}

// EmailCount is an author email and how many commits used it.
type EmailCount struct {
	Email   string
	Commits int
}

// Hash is the salted hash shared with the server (PHP: hash_hmac('sha256', $value, $salt)).
func Hash(salt, value string) string {
	m := hmac.New(sha256.New, []byte(salt))
	m.Write([]byte(value))
	return hex.EncodeToString(m.Sum(nil))
}

// EmailHash hashes an email the way the server does.
func EmailHash(salt, email string) string {
	return Hash(salt, strings.ToLower(strings.TrimSpace(email)))
}

// RepoKey is the opaque id of a repo: a salted hash of its normalized remote (or its path).
func RepoKey(salt, norm string) string {
	return "cl:" + Hash(salt, "repo:"+norm)[:24]
}

type matched struct {
	out    CommitOut
	at     time.Time
	langs  map[string]LangStat
	merged bool
}

// Collect reads every repo and builds the payload.
func Collect(o Options) (Payload, Report, error) {
	mine := map[string]bool{}
	for _, h := range o.EmailHashes {
		mine[strings.ToLower(h)] = true
	}
	for _, e := range o.ExtraEmails {
		mine[EmailHash(o.Salt, e)] = true
	}
	isMine := func(email string) bool { return email != "" && mine[EmailHash(o.Salt, email)] }

	lo := time.Date(o.Year, 1, 1, 0, 0, 0, 0, time.UTC).Add(-14 * time.Hour)
	hi := time.Date(o.Year+1, 1, 1, 0, 0, 0, 0, time.UTC).Add(14 * time.Hour)

	var rep Report
	unmatched := map[string]int{}
	commits := map[string]*matched{} // by hashed id: the same commit in two clones counts once
	order := []string{}
	repos := map[string]*RepoOut{}
	repoOrder := []string{}

	for i, r := range o.Repos {
		if o.Progress != nil {
			o.Progress(i, len(o.Repos), r.Path)
		}
		rep.Scanned++
		norm, host, name := NormalizeRemote(RemoteURL(r.Path))
		if norm == "" {
			abs, _ := filepath.Abs(r.Path)
			norm, host, name = "path:"+strings.ToLower(filepath.ToSlash(abs)), "other", filepath.Base(abs)
		}
		key := RepoKey(o.Salt, norm)
		shallow := IsShallow(r.Path)
		if shallow {
			rep.Warnings = append(rep.Warnings, r.Path+": shallow clone, older history is missing (run `git fetch --unshallow` there to count it)")
		}
		def, haveDef := DefaultBranchCommits(r.Path, o.Year)
		if _, ok := repos[key]; !ok {
			ro := &RepoOut{Key: key, Host: host, Languages: map[string]LangStat{}, Shallow: shallow}
			if r.ShowName && name != "" {
				n := name
				ro.Name = &n
			}
			repos[key] = ro
			repoOrder = append(repoOrder, key)
		}

		err := ReadLog(r.Path, o.Year, func(c RawCommit) {
			if c.AuthoredAt.Before(lo) || !c.AuthoredAt.Before(hi) {
				return
			}
			coauthored := false
			if !isMine(c.AuthorEmail) {
				for _, v := range c.CoAuthors {
					if _, e := ParseTrailer(v); isMine(e) {
						coauthored = true
						break
					}
				}
				if !coauthored {
					unmatched[strings.ToLower(c.AuthorEmail)]++
					return
				}
			}
			id := Hash(o.Salt, c.Hash)
			other := haveDef && !def[c.Hash]
			if prev, ok := commits[id]; ok && !(prev.out.OtherBranch && !other) {
				return // already counted from another clone
			}
			m := &matched{at: c.AuthoredAt, langs: map[string]LangStat{}, merged: c.Parents > 1}
			m.out = CommitOut{ID: id, Repo: key, At: c.AuthoredAt.Format(time.RFC3339), Coauthored: coauthored, OtherBranch: other, Merge: c.Parents > 1}
			if !m.merged {
				for _, f := range c.Files {
					m.out.Files++
					if f.Binary || Generated(f.Path) {
						continue
					}
					m.out.Additions += f.Add
					m.out.Deletions += f.Del
					if l := Language(f.Path); l != "" {
						s := m.langs[l]
						s.Additions += f.Add
						s.Deletions += f.Del
						s.Files++
						m.langs[l] = s
					}
				}
			}
			seen := map[string]bool{}
			for _, v := range c.CoAuthors {
				n, e := ParseTrailer(v)
				if isMine(e) {
					continue
				}
				if t := AITool(n, e); t != "" && !seen[t] {
					seen[t] = true
					m.out.AI = append(m.out.AI, t)
				}
			}
			if _, ok := commits[id]; !ok {
				order = append(order, id)
			}
			commits[id] = m
		})
		if err != nil {
			rep.Warnings = append(rep.Warnings, r.Path+": "+err.Error())
			continue
		}
	}

	p := Payload{Schema: SchemaVersion, Collector: o.Version, Year: o.Year, Repos: []RepoOut{}, Commits: []CommitOut{}}
	s := Summary{Daily: map[string]int{}, Languages: map[string]LangStat{}, AITools: map[string]int{}}
	sort.SliceStable(order, func(i, j int) bool { return commits[order[i]].at.Before(commits[order[j]].at) })
	for _, id := range order {
		m := commits[id]
		p.Commits = append(p.Commits, m.out)
		local := m.at // keeps the author's own offset
		if local.Year() != o.Year {
			continue // in the time-zone slack only; the server decides with your time zone
		}
		if m.out.OtherBranch {
			s.Totals.OtherBranchCommits++
			continue
		}
		ro := repos[m.out.Repo]
		day := local.Format("2006-01-02")
		s.Totals.Commits++
		s.Daily[day]++
		s.HourWeek[(int(local.Weekday())+6)%7][local.Hour()]++
		s.Totals.Additions += m.out.Additions
		s.Totals.Deletions += m.out.Deletions
		s.Totals.FilesChanged += m.out.Files
		if m.out.Coauthored {
			s.Totals.CoauthoredCommits++
		} else if len(m.out.AI) > 0 {
			s.Totals.AICommits++
			for _, t := range m.out.AI {
				s.AITools[t]++
			}
		}
		if ro != nil {
			ro.Commits++
			ro.Additions += m.out.Additions
			ro.Deletions += m.out.Deletions
			ro.Files += m.out.Files
			if ro.First == "" || day < ro.First {
				ro.First = day
			}
			if day > ro.Last {
				ro.Last = day
			}
		}
		for l, ls := range m.langs {
			addLang(s.Languages, l, ls)
			if ro != nil {
				addLang(ro.Languages, l, ls)
			}
		}
	}
	used := map[string]bool{}
	for _, c := range p.Commits {
		used[c.Repo] = true
	}
	for _, k := range repoOrder {
		if used[k] { // repos with none of your commits are not sent at all
			p.Repos = append(p.Repos, *repos[k])
		}
	}
	for _, r := range p.Repos {
		if r.Commits > 0 {
			s.Totals.Repos++
		}
	}
	p.Summary = s

	for e, n := range unmatched {
		if e != "" {
			rep.UnmatchedEmails = append(rep.UnmatchedEmails, EmailCount{e, n})
		}
	}
	sort.Slice(rep.UnmatchedEmails, func(i, j int) bool {
		a, b := rep.UnmatchedEmails[i], rep.UnmatchedEmails[j]
		return a.Commits > b.Commits || (a.Commits == b.Commits && a.Email < b.Email)
	})
	return p, rep, nil
}

func addLang(m map[string]LangStat, l string, s LangStat) {
	cur := m[l]
	cur.Additions += s.Additions
	cur.Deletions += s.Deletions
	cur.Files += s.Files
	m[l] = cur
}

// Split breaks a payload into parts of at most n commits each, for upload.
// Every part carries the repo list; the summary rides on the first part only.
func Split(p Payload, n int) []Payload {
	if n <= 0 || len(p.Commits) <= n {
		return []Payload{p}
	}
	var parts []Payload
	for i := 0; i < len(p.Commits); i += n {
		end := i + n
		if end > len(p.Commits) {
			end = len(p.Commits)
		}
		q := p
		q.Commits = p.Commits[i:end]
		if i > 0 {
			q.Summary = Summary{Daily: map[string]int{}, Languages: map[string]LangStat{}, AITools: map[string]int{}}
		}
		parts = append(parts, q)
	}
	return parts
}
