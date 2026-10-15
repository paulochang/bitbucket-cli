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
