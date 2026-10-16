package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInsecureEnvOverridesFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(`{"url":"https://x","token":"t","insecure":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BITBUCKET_CONFIG", p)
	t.Setenv("BITBUCKET_URL", "")
	t.Setenv("BITBUCKET_TOKEN", "")
	cases := []struct {
		env  string
		set  bool
		want bool
	}{{"", false, true}, {"0", true, false}, {"false", true, false}, {"1", true, true}, {"TRUE", true, true}}
	for _, tc := range cases {
		if tc.set {
			t.Setenv("BITBUCKET_INSECURE", tc.env)
		} else {
			t.Setenv("BITBUCKET_INSECURE", "")
		}
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		if c.Insecure != tc.want {
			t.Errorf("env %q (set=%v): Insecure=%v, want %v", tc.env, tc.set, c.Insecure, tc.want)
		}
	}
}
