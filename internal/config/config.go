// Package config loads connection settings from env vars or a 0600 file.
package config

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	URL      string `json:"url"`
	Token    string `json:"token,omitempty"`
	Insecure bool   `json:"insecure,omitempty"`
	CAFile   string `json:"ca_file,omitempty"`

	// TokenInKeychain records that login stored the token in the macOS keychain
	// (account Origin(URL)) instead of in the file.
	TokenInKeychain bool `json:"token_in_keychain,omitempty"`

	// TokenFrom names where Token came from: "BITBUCKET_TOKEN", "stdin" (check),
	// TokenFromKeychain or the config file path.
	TokenFrom string `json:"-"`
}

func dir() (string, error) {
	if p := os.Getenv("BITBUCKET_CONFIG"); p != "" {
		return filepath.Dir(p), nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".config", "bitbucket-cli"), nil
}

// Path returns the config file location (BITBUCKET_CONFIG or ~/.config/bitbucket-cli/config.json).
func Path() (string, error) {
	if p := os.Getenv("BITBUCKET_CONFIG"); p != "" {
		return p, nil
	}
	d, err := dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.json"), nil
}

// CachePath returns the detected-base-URL cache file (cache.json next to the config file).
func CachePath() string {
	d, err := dir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "cache.json")
}

// LogPath returns the usage log file: BBS_LOG_FILE when non-empty, else bbs.log
// next to the config file. "" (home dir unknown) means logging is off.
func LogPath() string {
	if p := os.Getenv("BBS_LOG_FILE"); p != "" {
		return p
	}
	d, err := dir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "bbs.log")
}

// Keychain-backed tokens: see keychain.go.

// LoadFile reads only the config file (no environment overlay, no keychain). A
// missing file yields an empty config. Use it when the result will be written
// back, so environment values are never persisted.
func LoadFile() (*Config, error) {
	c := &Config{}
	p, err := Path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, c); err != nil {
			return nil, errors.New("invalid config file " + p + ": " + err.Error())
		}
	case !errors.Is(err, os.ErrNotExist):
		return nil, err
	}
	return c, nil
}

// Opts tunes LoadWith.
type Opts struct {
	// URL, when set, replaces BITBUCKET_URL (the check command's --url).
	URL string
	// NoKeychain skips the keychain read (a token supplied another way).
	NoKeychain bool
}

// Load reads the config file (if present) and overlays environment variables.
// The token comes from BITBUCKET_TOKEN, else the config file, else the keychain
// (only when the file says token_in_keychain). Saved credentials belong to the
// saved server: a different BITBUCKET_URL never gets them.
func Load() (*Config, error) { return LoadWith(Opts{}) }

// LoadWith is Load with options.
func LoadWith(o Opts) (*Config, error) {
	c, err := LoadFile()
	if err != nil {
		return nil, err
	}
	p, err := Path()
	if err != nil {
		return nil, err
	}
	fileURL := c.URL
	if c.Token != "" {
		c.TokenFrom = p
	}
	if v := strings.TrimSpace(os.Getenv("BITBUCKET_URL")); v != "" {
		c.URL = v
	}
	if o.URL != "" {
		c.URL = strings.TrimSpace(o.URL)
	}
	if c.URL != fileURL && (fileURL == "" || !SameServer(fileURL, c.URL)) {
		// Saved credentials belong to the saved server: the token (file or
		// keychain), and the TLS exceptions made for it, never go to another
		// URL. A saved token with no saved URL belongs to no server at all.
		c.Token, c.TokenFrom, c.TokenInKeychain = "", "", false
		if fileURL != "" {
			c.Insecure, c.CAFile = false, ""
		}
	}
	if v := os.Getenv("BITBUCKET_TOKEN"); v != "" {
		c.Token, c.TokenFrom = v, "BITBUCKET_TOKEN"
	}
	if v := os.Getenv("BITBUCKET_CA_FILE"); v != "" {
		c.CAFile = v
	}
	if v := os.Getenv("BITBUCKET_INSECURE"); v != "" {
		// An explicit value wins over the config file, so "0"/"false" turns insecure off.
		if b, err := strconv.ParseBool(v); err == nil {
			c.Insecure = b
		}
	}
	c.URL = strings.TrimRight(c.URL, "/")
	// The keychain is read only when login put the token there and nothing else
	// supplied one; it is looked up by the effective URL.
	if c.Token == "" && c.TokenInKeychain && !o.NoKeychain && Keychain != nil {
		t, err := Keychain.Get(Origin(c.URL))
		if err != nil && !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		if t != "" {
			c.Token, c.TokenFrom = t, TokenFromKeychain
		}
	}
	return c, nil
}

// TokenFromKeychain is the Config.TokenFrom of a token read from the keychain.
const TokenFromKeychain = "keychain (bitbucket-cli)"

// SameServer reports whether two base URLs name the same scheme and host,
// ignoring case, a trailing slash, the path and a default port.
func SameServer(a, b string) bool { return origin(a) == origin(b) }

func origin(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" || (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") { // IPv6 literal
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

// Save writes the config with 0600 permissions. The data goes to a 0600 temp
// file in the same directory that is renamed over the target, so secrets are
// never visible with looser permissions and a failed write keeps the old file.
// A symlinked config file is written through, so the link survives.
func Save(c *Config) (string, error) {
	p, err := Path()
	if err != nil {
		return "", err
	}
	// Write through a symlinked config (stow, chezmoi) instead of replacing the
	// link; a missing or dangling path keeps its own name.
	target := p
	if r, err := filepath.EvalSymlinks(p); err == nil {
		target = r
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, ".config-*.tmp") // created 0600
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, target); err != nil {
		return "", err
	}
	ok = true
	return p, nil
}
