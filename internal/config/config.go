// Package config loads connection settings from env vars or a 0600 file.
package config

import (
	"encoding/json"
	"errors"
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

	// TokenFrom names where Token came from: "BITBUCKET_TOKEN" or the config file path.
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

// Load reads the config file (if present) and overlays environment variables.
func Load() (*Config, error) {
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
	if v := os.Getenv("BITBUCKET_URL"); v != "" {
		c.URL = v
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
	if c.Token != "" && c.TokenFrom == "" {
		c.TokenFrom = p
	}
	c.URL = strings.TrimRight(c.URL, "/")
	return c, nil
}
