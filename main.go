// Command diffed reads your local git history and uploads only numbers to Diffed.
//
//	diffed login            link this machine to your Diffed account (device code)
//	diffed scan [paths]     find git repos under the given folders
//	diffed repos            list them; `diffed name <n> on` sends one repo's name
//	diffed preview          print exactly what `push` would upload
//	diffed push             upload it
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/itsnothyun/diffed-collector/internal/api"
	"github.com/itsnothyun/diffed-collector/internal/collect"
	"github.com/itsnothyun/diffed-collector/internal/config"
	"github.com/itsnothyun/diffed-collector/internal/scan"
)

// version is set at build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

// uploadPart keeps each request well under 1 MB once gzipped.
const uploadPart = 4000

const usage = `diffed: your year in code, from your own machine. Only numbers leave it.

Usage:
  diffed login [--server URL] [--no-browser]   link this machine to your Diffed account
  diffed scan [paths...] [--depth N]           find git repos (default: your usual code folders)
  diffed repos                                 list the repos it will read
  diffed name <number|path> on|off             send that repo's name instead of a hash
  diffed forget <number|path>                  stop reading a repo
  diffed preview [--out file] [--email e]      print exactly what push would upload
  diffed push [--yes] [--email e]              upload it
  diffed logout                                revoke this machine's sign-in
  diffed version

What is uploaded: per commit a salted hash of its id, its time, lines added and removed, files
changed, whether you were a co-author, AI tool keys from Co-authored-by trailers, and per repo a
salted hash of its remote (or its name, if you turn that on), commit and line totals and lines per
language. Never code, diffs, file names, commit messages, branch names or other people's emails.
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr, os.Stdin); err != nil {
		fmt.Fprintln(os.Stderr, "diffed:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer, stdin io.Reader) error {
	if len(args) == 0 {
		fmt.Fprint(stdout, usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "login":
		return cmdLogin(rest, stdout, stderr)
	case "logout":
		return cmdLogout(stdout)
	case "scan":
		return cmdScan(rest, stdout)
	case "repos":
		return cmdRepos(stdout)
	case "name":
		return cmdName(rest, stdout)
	case "forget":
		return cmdForget(rest, stdout)
	case "preview":
		return cmdPreview(rest, stdout, stderr)
	case "push":
		return cmdPush(rest, stdout, stderr, stdin)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, "diffed", version, runtime.GOOS+"/"+runtime.GOARCH)
		return nil
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return nil
	}
	return fmt.Errorf("unknown command %q (try `diffed help`)", cmd)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

func cmdLogin(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	server := fs.String("server", "", "Diffed server (default "+config.DefaultServer+", or $DIFFED_SERVER)")
	noBrowser := fs.Bool("no-browser", false, "don't open a browser")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if *server != "" {
		cfg.Server = *server
	} else if env := os.Getenv("DIFFED_SERVER"); env != "" {
		cfg.Server = env
	}
	ctx := context.Background()
	c := api.New(cfg.ServerURL(), "", version)
	d, err := c.StartDevice(ctx)
	if err != nil {
		return fmt.Errorf("could not reach %s: %w", cfg.ServerURL(), err)
	}
	fmt.Fprintf(stdout, "\n  Open %s and enter this code while signed in to Diffed:\n\n      %s\n\n", d.VerificationURI, d.UserCode)
	if !*noBrowser && d.VerificationURIComplete != "" {
		openBrowser(d.VerificationURIComplete)
	}
	fmt.Fprintln(stdout, "  Waiting for you to approve it…")
	tok, err := c.WaitForToken(ctx, d, time.Sleep)
	switch {
	case errors.Is(err, api.ErrDenied):
		return errors.New("the code was declined on the website")
	case errors.Is(err, api.ErrExpired):
		return errors.New("the code expired; run `diffed login` again")
	case err != nil:
		return err
	}
	cfg.Token = tok
	if err := refreshAccount(ctx, cfg); err != nil {
		return err
	}
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\n  Signed in as %s. Next: `diffed scan`, then `diffed preview`.\n", cfg.Login)
	if len(cfg.EmailHashes) == 0 {
		fmt.Fprintln(stderr, "  Note: Diffed doesn't know your commit emails yet. Re-sync once on the website, or pass --email you@example.com to preview and push.")
	}
	return nil
}

func refreshAccount(ctx context.Context, cfg *config.Config) error {
	me, err := api.New(cfg.ServerURL(), cfg.Token, version).Me(ctx)
	if err != nil {
		var e *api.Error
		if errors.As(err, &e) && e.Status == 401 {
			return errors.New("this machine is not signed in (or the sign-in was revoked); run `diffed login`")
		}
		return err
	}
	cfg.Login, cfg.Salt, cfg.EmailHashes, cfg.Year = me.Login, me.Salt, me.EmailHashes, me.Year
	return nil
}

func cmdLogout(stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if cfg.Token != "" {
		_ = api.New(cfg.ServerURL(), cfg.Token, version).Logout(context.Background())
	}
	cfg.Token, cfg.Salt, cfg.EmailHashes, cfg.Login = "", "", nil, ""
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "Signed out. The token was revoked on the server.")
	return nil
}

func cmdScan(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	depth := fs.Int("depth", 6, "how many folders deep to look")
	if err := fs.Parse(reorder(args)); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	roots := fs.Args()
	if len(roots) == 0 {
		roots = scan.DefaultRoots()
		if len(roots) == 0 {
			roots = []string{"."}
		}
	}
	fmt.Fprintf(stdout, "Looking for git repos in %s\n", strings.Join(roots, ", "))
	found := scan.Find(roots, *depth)
	added := cfg.AddRepos(found)
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Found %d repos (%d new). `diffed repos` lists them; `diffed preview` shows what would be uploaded.\n", len(found), added)
	return nil
}

func cmdRepos(stdout io.Writer) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if len(cfg.Repos) == 0 {
		fmt.Fprintln(stdout, "No repos yet. Run `diffed scan [folders]`.")
		return nil
	}
	for i, r := range cfg.Repos {
		mode := "hashed"
		if r.ShowName {
			mode = "name sent"
		}
		fmt.Fprintf(stdout, "%3d  %-9s  %s\n", i+1, mode, r.Path)
	}
	fmt.Fprintln(stdout, "\nRepo names are sent as a salted hash. `diffed name <n> on` sends one repo's owner/name instead.")
	return nil
}

func findRepo(cfg *config.Config, ref string) (int, error) {
	if n, err := strconv.Atoi(ref); err == nil {
		if n < 1 || n > len(cfg.Repos) {
			return 0, fmt.Errorf("no repo number %d (see `diffed repos`)", n)
		}
		return n - 1, nil
	}
	abs, _ := filepath.Abs(ref)
	for i, r := range cfg.Repos {
		if strings.EqualFold(filepath.Clean(r.Path), filepath.Clean(abs)) {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%s is not in the list (run `diffed scan %s`)", ref, ref)
}

func cmdName(args []string, stdout io.Writer) error {
	if len(args) != 2 || (args[1] != "on" && args[1] != "off") {
		return errors.New("usage: diffed name <number|path> on|off")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	i, err := findRepo(cfg, args[0])
	if err != nil {
		return err
	}
	cfg.Repos[i].ShowName = args[1] == "on"
	if err := cfg.Save(); err != nil {
		return err
	}
	if cfg.Repos[i].ShowName {
		fmt.Fprintf(stdout, "%s: its owner/name will be sent (only you see it unless you reveal it on a card).\n", cfg.Repos[i].Path)
	} else {
		fmt.Fprintf(stdout, "%s: only a salted hash will be sent.\n", cfg.Repos[i].Path)
	}
	return nil
}

func cmdForget(args []string, stdout io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: diffed forget <number|path>")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	i, err := findRepo(cfg, args[0])
	if err != nil {
		return err
	}
	p := cfg.Repos[i].Path
	cfg.Repos = append(cfg.Repos[:i], cfg.Repos[i+1:]...)
	if err := cfg.Save(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Won't read %s any more.\n", p)
	return nil
}

type buildFlags struct {
	emails multi
	year   int
}

func (b *buildFlags) register(fs *flag.FlagSet) {
	fs.Var(&b.emails, "email", "also count commits from this email (repeatable; stays on this machine)")
	fs.IntVar(&b.year, "year", 0, "year to read (default: the year Diffed is showing)")
}

func build(cfg *config.Config, b buildFlags, stderr io.Writer) (collect.Payload, collect.Report, error) {
	if cfg.Token == "" || cfg.Salt == "" {
		return collect.Payload{}, collect.Report{}, errors.New("not signed in; run `diffed login` first (the commit ids are hashed with your account's key)")
	}
	if len(cfg.Repos) == 0 {
		return collect.Payload{}, collect.Report{}, errors.New("no repos yet; run `diffed scan [folders]` first")
	}
	if _, err := exec.LookPath("git"); err != nil {
		return collect.Payload{}, collect.Report{}, errors.New("git is not on your PATH")
	}
	year := b.year
	if year == 0 {
		year = cfg.Year
	}
	if year == 0 {
		year = time.Now().Year()
	}
	if len(cfg.EmailHashes) == 0 && len(b.emails) == 0 && len(cfg.ExtraEmails) == 0 {
		return collect.Payload{}, collect.Report{}, errors.New("Diffed doesn't know your commit emails yet: re-sync once on the website, or pass --email you@example.com")
	}
	var repos []collect.RepoInput
	for _, r := range cfg.Repos {
		repos = append(repos, collect.RepoInput{Path: r.Path, ShowName: r.ShowName})
	}
	return collect.Collect(collect.Options{
		Year: year, Salt: cfg.Salt, EmailHashes: cfg.EmailHashes, ExtraEmails: append(append([]string{}, cfg.ExtraEmails...), b.emails...),
		Repos: repos, Version: version,
		Progress: func(done, total int, repo string) {
			fmt.Fprintf(stderr, "\r  reading %d/%d repos…", done+1, total)
		},
	})
}

func summarize(w io.Writer, p collect.Payload, rep collect.Report) {
	t := p.Summary.Totals
	fmt.Fprintf(w, "\r  Read %d repos for %d.                \n", rep.Scanned, p.Year)
	fmt.Fprintf(w, "  %d commits by you in %d repos, %d active days, +%d −%d lines, %d files changed.\n",
		t.Commits, t.Repos, len(p.Summary.Daily), t.Additions, t.Deletions, t.FilesChanged)
	if t.OtherBranchCommits > 0 {
		fmt.Fprintf(w, "  %d more on other branches (shown apart, as on the website).\n", t.OtherBranchCommits)
	}
	if t.AICommits > 0 {
		var keys []string
		for k := range p.Summary.AITools {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		fmt.Fprintf(w, "  %d with an AI co-author (%s).\n", t.AICommits, strings.Join(keys, ", "))
	}
	for _, wn := range rep.Warnings {
		fmt.Fprintln(w, "  ! "+wn)
	}
	if len(rep.UnmatchedEmails) > 0 && t.Commits == 0 {
		fmt.Fprintln(w, "  None of these commits used an email Diffed knows. Emails seen (yours? add with --email):")
		for i, e := range rep.UnmatchedEmails {
			if i == 5 {
				break
			}
			fmt.Fprintf(w, "     %s (%d commits)\n", e.Email, e.Commits)
		}
	}
}

func cmdPreview(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	out := fs.String("out", "", "write the JSON to this file instead of the screen")
	var b buildFlags
	b.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	p, rep, err := build(cfg, b, stderr)
	if err != nil {
		return err
	}
	summarize(stderr, p, rep)
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	if *out != "" {
		if err := os.WriteFile(*out, append(data, '\n'), 0o600); err != nil {
			return err
		}
		fmt.Fprintf(stderr, "  Wrote the exact upload (%d KB) to %s.\n", len(data)/1024+1, *out)
		return nil
	}
	fmt.Fprintln(stdout, string(data))
	return nil
}

func cmdPush(args []string, stdout, stderr io.Writer, stdin io.Reader) error {
	fs := flag.NewFlagSet("push", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "don't ask before uploading")
	var b buildFlags
	b.register(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	if cfg.Token != "" {
		if err := refreshAccount(ctx, cfg); err != nil {
			return err
		}
		_ = cfg.Save()
	}
	p, rep, err := build(cfg, b, stderr)
	if err != nil {
		return err
	}
	summarize(stderr, p, rep)
	if len(p.Commits) == 0 {
		fmt.Fprintln(stdout, "Nothing to upload.")
		return nil
	}
	if !*yes {
		fmt.Fprintf(stdout, "Upload these numbers to %s as %s? `diffed preview` shows every byte. [y/N] ", cfg.ServerURL(), cfg.Login)
		line, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
			fmt.Fprintln(stdout, "Nothing was uploaded.")
			return nil
		}
	}
	c := api.New(cfg.ServerURL(), cfg.Token, version)
	var last *api.UploadResult
	added, dup := 0, 0
	for _, part := range collect.Split(p, uploadPart) {
		data, err := json.Marshal(part)
		if err != nil {
			return err
		}
		r, err := c.Upload(ctx, data)
		if err != nil {
			return fmt.Errorf("upload failed: %w", err)
		}
		added += r.Added
		dup += r.Duplicates
		last = r
	}
	fmt.Fprintf(stdout, "Uploaded. %d new commits merged, %d were already counted from GitHub or an earlier upload.\n", added, dup)
	if last != nil && last.WrapURL != "" {
		fmt.Fprintf(stdout, "Open %s\n", last.WrapURL)
	}
	return nil
}

// reorder lets flags come after positional args (`diffed scan ~/code --depth 3`).
func reorder(args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if !strings.Contains(a, "=") && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, a)
	}
	return append(flags, pos...)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}
