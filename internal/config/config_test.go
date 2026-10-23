package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnvOverridesFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	os.WriteFile(p, []byte(`{"url":"http://file/","token":"ft"}`), 0o600)
	t.Setenv("BITBUCKET_CONFIG", p)
	t.Setenv("BITBUCKET_URL", "")
	t.Setenv("BITBUCKET_TOKEN", "et")
	t.Setenv("BITBUCKET_INSECURE", "true")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.URL != "http://file" || c.Token != "et" || !c.Insecure {
		t.Fatalf("%+v", c)
	}
	if CachePath() != filepath.Join(dir, "cache.json") {
		t.Fatal(CachePath())
	}
}

func TestLogPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("BITBUCKET_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("BBS_LOG_FILE", "")
	if got := LogPath(); got != filepath.Join(dir, "bbs.log") {
		t.Errorf("default: %q", got)
	}
	t.Setenv("BBS_LOG_FILE", "/tmp/elsewhere.log")
	if got := LogPath(); got != "/tmp/elsewhere.log" {
		t.Errorf("override: %q", got)
	}
}

func TestLogPathNoHome(t *testing.T) {
	t.Setenv("BITBUCKET_CONFIG", "")
	t.Setenv("BBS_LOG_FILE", "")
	t.Setenv("HOME", "")
	if got := LogPath(); got != "" {
		t.Errorf("no home dir: %q, want logging off", got)
	}
}

func TestTokenFrom(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"url":"http://file/","token":"ft","TokenFrom":"x"}`), 0o600)
	t.Setenv("BITBUCKET_CONFIG", p)
	t.Setenv("BITBUCKET_URL", "")
	t.Setenv("BITBUCKET_TOKEN", "")
	c, err := Load()
	if err != nil || c.TokenFrom != p {
		t.Fatalf("file: %+v %v", c, err)
	}
	t.Setenv("BITBUCKET_TOKEN", "et")
	if c, err = Load(); err != nil || c.TokenFrom != "BITBUCKET_TOKEN" {
		t.Fatalf("env: %+v %v", c, err)
	}
}
