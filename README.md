# diffed: the local collector

A single static binary that reads `git log` in clones on your machine and uploads **numbers only** to your [Diffed](https://diffed.xyz) Wrapped. It covers what the GitHub sign-in can't see: GitLab, Bitbucket, Azure DevOps, company Git servers, SSO-locked orgs, and every branch.

Open source (MIT), so you can read exactly what it sends before you run it.

## The privacy promise

- **Numbers only.** No code, diffs, file names, paths, branch names, commit messages, remote URLs or machine names ever leave your machine.
- **You see it first.** `diffed preview` prints the exact JSON `diffed push` would send, and `push` asks before it uploads.
- **Hashed ids.** Commit ids and repo names are salted HMACs; a repo's real `owner/name` is sent only if you turn it on for that repo.
- **Yours to delete.** `diffed logout` revokes this machine; Delete my data on diffed.xyz removes every upload.

## Install

Download the binary for your system from the [latest release](https://github.com/itsnothyun/diffed-collector/releases/latest), check it against `SHA256SUMS`, and put it on your PATH as `diffed`. It needs `git` on your PATH.

```sh
# macOS (Apple silicon; use darwin_amd64 on Intel)
curl -fLO https://github.com/itsnothyun/diffed-collector/releases/latest/download/diffed_darwin_arm64
curl -fLO https://github.com/itsnothyun/diffed-collector/releases/latest/download/SHA256SUMS
shasum -a 256 --ignore-missing -c SHA256SUMS
chmod +x diffed_darwin_arm64 && sudo mv diffed_darwin_arm64 /usr/local/bin/diffed

# Linux (x86-64; use linux_arm64 on ARM)
curl -fLO https://github.com/itsnothyun/diffed-collector/releases/latest/download/diffed_linux_amd64
curl -fLO https://github.com/itsnothyun/diffed-collector/releases/latest/download/SHA256SUMS
sha256sum --ignore-missing -c SHA256SUMS
chmod +x diffed_linux_amd64 && sudo mv diffed_linux_amd64 /usr/local/bin/diffed
```

Windows (PowerShell): download `diffed_windows_amd64.exe` (or `_arm64`), compare `Get-FileHash .\diffed_windows_amd64.exe` with `SHA256SUMS`, rename it to `diffed.exe` and put it in a folder on your PATH.

Or build it yourself with Go 1.22+: `go install github.com/itsnothyun/diffed-collector@latest` (the binary is then called `diffed-collector`).

### The binaries are not code-signed yet

- **Windows:** SmartScreen may say "Windows protected your PC". Click **More info**, then **Run anyway**. If the file is blocked, right-click it, open **Properties**, tick **Unblock**, then **OK**.
- **macOS:** Gatekeeper blocks a downloaded binary from an unidentified developer. Run `xattr -d com.apple.quarantine /usr/local/bin/diffed` once, or allow it in **System Settings → Privacy & Security → Open Anyway** after the first try.

Checking `SHA256SUMS` (above) confirms you got the file the release built.

## Use

```sh
diffed login            # shows a short code; approve it at https://diffed.xyz/device
diffed scan ~/code      # finds git repos (no paths: ~/code, ~/projects, ~/src, ~/work, …)
diffed repos            # lists them; `diffed name 3 on` sends repo 3's owner/name instead of a hash
diffed preview          # prints the exact JSON push would send (--out file.json to save it)
diffed push             # asks, then uploads
diffed logout           # revokes this machine's sign-in on the server
```

More at https://diffed.xyz/collector.

## What it reads and what it sends

It runs, per repo (read-only, nothing touches the network but the upload):

```
git log --all --since=<Dec 30 of last year> --format=<hash, parents, author date, author email, Co-authored-by trailers> --numstat -M
git rev-list --since=… <origin/HEAD or HEAD>      # which commits are on the default branch
git config --get remote.origin.url                # hashed, never sent
git rev-parse --is-shallow-repository
```

| Sent | Never sent |
|---|---|
| Per commit: HMAC-SHA256 of the SHA (keyed with your account's salt, the same hash the GitHub sync stores, so nothing is counted twice), author time with its UTC offset, lines added/removed, files changed, author or co-author, merge, default branch or not | Code, diffs, file contents |
| AI tool keys from `Co-authored-by` trailers (`claude`, `copilot`, …) | File names and paths, branch names |
| Per repo: `cl:` + 24 hex of an HMAC of the normalized remote URL (or of the path, with no remote), host type, totals, lines per language | Commit messages |
| The repo's `owner/name`, only if you ran `diffed name <n> on` | Other people's names and emails |
| A summary (per day, hour of week, language, totals) computed locally | Remote URLs, machine name, local paths |

Which commits are yours: the server sends salted hashes of the verified emails on your GitHub account (plus GitHub's noreply addresses). The collector hashes each commit's author email and co-author emails the same way and compares. `--email you@work.example` adds an email for one run; it is hashed locally and never sent.

Lines in lockfiles, `vendor/`, `node_modules/`, `dist/`, `build/` and minified files are left out of line totals (the files still count as changed). Languages come from file extensions.

## On the server

`POST /api/collector/upload` (bearer token from the device sign-in, gzip JSON, ≤ 1 MB compressed, ≤ 5,000 commits per request; the CLI splits bigger years). Each commit becomes a row in the same hashed ledger the GitHub sync uses (`commit_facts`, `source = collector`). A commit GitHub already counted is skipped; a later GitHub sync takes over a collector row. Stories show collector commits as **Self-reported via collector**, and cards never call them "Verified via GitHub". Delete my data removes uploads, sign-ins and the email hashes.

## Develop

```sh
go test ./...                 # needs git
go build -o diffed .
DIFFED_SERVER=http://127.0.0.1:8090 ./diffed login   # against a local Diffed server
DIFFED_CONFIG=/tmp/diffed.json ./diffed …             # use a throwaway config file
```

Config lives in your OS config folder (`diffed/config.json`, mode 0600): server, token, login, salt, email hashes, repo list and per-repo name choices.

The AI co-author table in `internal/collect/ai.go` mirrors the Diffed server's; a test compares the two when this code sits next to the server source.

## Releases

`.github/workflows/ci.yml` tests on Linux, macOS and Windows and builds `diffed_{linux,darwin,windows}_{amd64,arm64}` plus `SHA256SUMS`. Pushing a `collector-vX.Y.Z` tag stamps that version into the binaries and publishes them as a GitHub Release.

## License

MIT. See [LICENSE](LICENSE).
