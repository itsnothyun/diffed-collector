// Package config keeps the collector's local settings in one JSON file, readable only by you.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// DefaultServer is where the collector uploads unless told otherwise.
const DefaultServer = "https://diffed.xyz"

// Repo is one repo the collector reads, and whether you chose to send its name.
type Repo struct {
	Path     string `json:"path"`
	ShowName bool   `json:"show_name"`
}

// Config is stored at Path().
type Config struct {
	Server      string   `json:"server"`
	Token       string   `json:"token,omitempty"`
	Login       string   `json:"login,omitempty"`
	Year        int      `json:"year,omitempty"`
	Salt        string   `json:"salt,omitempty"`
	EmailHashes []string `json:"email_hashes,omitempty"`
	ExtraEmails []string `json:"extra_emails,omitempty"`
	Repos       []Repo   `json:"repos"`
}

// Path is $DIFFED_CONFIG, or diffed/config.json in the OS config folder.
func Path() (string, error) {
	if p := os.Getenv("DIFFED_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "diffed", "config.json"), nil
}

// Load reads the config, or returns an empty one.
func Load() (*Config, error) {
	p, err := Path()
	if err != nil {
		return nil, err
	}
	c := &Config{}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		c.Server = DefaultServer
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	if c.Server == "" {
		c.Server = DefaultServer
	}
	return c, nil
}

// Save writes the config with owner-only permissions (it holds your collector token).
func (c *Config) Save() error {
	p, err := Path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// AddRepos merges newly found paths in, keeping each known repo's name choice.
func (c *Config) AddRepos(paths []string) (added int) {
	known := map[string]bool{}
	for _, r := range c.Repos {
		known[strings.ToLower(filepath.Clean(r.Path))] = true
	}
	for _, p := range paths {
		if k := strings.ToLower(filepath.Clean(p)); !known[k] {
			known[k] = true
			c.Repos = append(c.Repos, Repo{Path: p})
			added++
		}
	}
	return added
}

// ServerURL trims a trailing slash.
func (c *Config) ServerURL() string { return strings.TrimRight(c.Server, "/") }
