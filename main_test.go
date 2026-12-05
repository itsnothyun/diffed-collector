package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/itsnothyun/diffed-collector/internal/collect"
)

// A fake Diffed server and a real git repo: login → scan → name → preview → push.
func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	const salt = "e2e-salt"
	var uploaded []collect.Payload
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/collector/device":
			json.NewEncoder(w).Encode(map[string]any{"device_code": "d", "user_code": "WXYZ-1234", "verification_uri": "http://x/device", "interval": 0, "expires_in": 60})
		case "/api/collector/token":
			json.NewEncoder(w).Encode(map[string]string{"token": "tok-1"})
		case "/api/collector/me":
			if r.Header.Get("Authorization") != "Bearer tok-1" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"login": "octo", "year": 2026, "salt": salt, "email_hashes": []string{collect.EmailHash(salt, "octo@example.com")}})
		case "/api/collector/upload":
			zr, _ := gzip.NewReader(r.Body)
			b, _ := io.ReadAll(zr)
			var p collect.Payload
			if err := json.Unmarshal(b, &p); err != nil {
				t.Error(err)
			}
			uploaded = append(uploaded, p)
			json.NewEncoder(w).Encode(map[string]any{"received": len(p.Commits), "added": len(p.Commits), "wrap_url": "http://x/wrap"})
		case "/api/collector/token/revoke":
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	t.Setenv("DIFFED_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	root := t.TempDir()
	repo := filepath.Join(root, "proj")
	os.MkdirAll(repo, 0o755)
	g := func(env []string, args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), append([]string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_AUTHOR_NAME=O", "GIT_AUTHOR_EMAIL=octo@example.com", "GIT_COMMITTER_NAME=O", "GIT_COMMITTER_EMAIL=o@x", "GIT_AUTHOR_DATE=2026-05-05T10:00:00Z", "GIT_COMMITTER_DATE=2026-05-05T10:00:00Z"}, env...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	g(nil, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644)
	g(nil, "add", ".")
	g(nil, "commit", "-q", "-m", "secret message")

	var out, errb bytes.Buffer
	step := func(stdin string, args ...string) string {
		t.Helper()
		out.Reset()
		errb.Reset()
		if err := run(args, &out, &errb, strings.NewReader(stdin)); err != nil {
			t.Fatalf("diffed %v: %v\n%s%s", args, err, out.String(), errb.String())
		}
		return out.String()
	}
	if s := step("", "login", "--server", srv.URL, "--no-browser"); !strings.Contains(s, "WXYZ-1234") || !strings.Contains(s, "Signed in as octo") {
		t.Fatal(s)
	}
	if s := step("", "scan", root); !strings.Contains(s, "Found 1 repos") {
		t.Fatal(s)
	}
	step("", "name", "1", "on")
	preview := step("", "preview")
	if !strings.Contains(preview, `"name": "proj"`) || strings.Contains(preview, "secret message") || strings.Contains(preview, "a.go") {
		t.Fatalf("preview: %s", preview)
	}
	if s := step("n\n", "push"); !strings.Contains(s, "Nothing was uploaded") || len(uploaded) != 0 {
		t.Fatal("declining must not upload:", s)
	}
	if s := step("y\n", "push"); !strings.Contains(s, "1 new commits merged") || len(uploaded) != 1 {
		t.Fatal(s)
	}
	// What was pushed is byte-for-byte what preview printed.
	var pv collect.Payload
	json.Unmarshal([]byte(preview), &pv)
	a, _ := json.Marshal(pv)
	b, _ := json.Marshal(uploaded[0])
	if !bytes.Equal(a, b) {
		t.Errorf("push differs from preview:\n%s\n%s", a, b)
	}
}

func TestReorder(t *testing.T) {
	got := strings.Join(reorder([]string{"~/code", "--depth", "3", "~/work", "--x=1"}), " ")
	if got != "--depth 3 --x=1 ~/code ~/work" {
		t.Fatal(got)
	}
}
