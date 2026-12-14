package config

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type memKeychain map[string]string

func (m memKeychain) Get(s string) (string, error) {
	if t, ok := m[s]; ok {
		return t, nil
	}
	return "", ErrNotFound
}
func (m memKeychain) Set(s, t string) error { m[s] = t; return nil }
func (m memKeychain) Delete(s string) error { delete(m, s); return nil }

type brokenKeychain struct{ memKeychain }

func (brokenKeychain) Get(string) (string, error) { return "", errors.New("keychain locked") }

func loadWith(t *testing.T, file string, kc KeychainStore, env map[string]string) *Config {
	t.Helper()
	c, err := tryLoad(t, file, kc, env)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func tryLoad(t *testing.T, file string, kc KeychainStore, env map[string]string) (*Config, error) {
	t.Helper()
	for _, k := range []string{"BITBUCKET_URL", "BITBUCKET_TOKEN", "BITBUCKET_CA_FILE", "BITBUCKET_INSECURE"} {
		t.Setenv(k, env[k])
	}
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(file), 0o600)
	t.Setenv("BITBUCKET_CONFIG", p)
	Keychain = kc
	t.Cleanup(func() { Keychain = nil })
	return Load()
}

func TestLoadTokenPrecedence(t *testing.T) {
	kc := memKeychain{"https://b.example.com": "kc-pat"}
	marked := `{"url":"https://B.example.com/git/","token_in_keychain":true}`
	c := loadWith(t, marked, kc, nil)
	if c.Token != "kc-pat" || c.TokenFrom != "keychain (bitbucket-cli)" {
		t.Errorf("keychain: %q from %q", c.Token, c.TokenFrom)
	}
	// no marker: the keychain is never read
	if c := loadWith(t, `{"url":"https://b.example.com"}`, kc, nil); c.Token != "" {
		t.Errorf("no marker: token = %q", c.Token)
	}
	// env beats the keychain
	if c := loadWith(t, marked, kc, map[string]string{"BITBUCKET_TOKEN": "env"}); c.Token != "env" || c.TokenFrom != "BITBUCKET_TOKEN" {
		t.Errorf("env: %q from %q", c.Token, c.TokenFrom)
	}
	// the file token beats the keychain, and the keychain is not read at all
	file := `{"url":"https://b.example.com","token":"ft","token_in_keychain":true}`
	if c := loadWith(t, file, brokenKeychain{}, nil); c.Token != "ft" || !strings.HasSuffix(c.TokenFrom, "config.json") {
		t.Errorf("file: %q from %q", c.Token, c.TokenFrom)
	}
	// env beats the file
	if c := loadWith(t, file, kc, map[string]string{"BITBUCKET_TOKEN": "env"}); c.Token != "env" {
		t.Errorf("env over file: %q", c.Token)
	}
	// marker but the item is gone: no token, no error
	if c := loadWith(t, marked, memKeychain{}, nil); c.Token != "" {
		t.Errorf("missing item: %q", c.Token)
	}
	// a keychain failure is an error
	if _, err := tryLoad(t, marked, brokenKeychain{}, nil); err == nil {
		t.Error("broken keychain: want an error")
	}
	// no keychain on this platform: the marker alone yields nothing
	if c := loadWith(t, marked, nil, nil); c.Token != "" {
		t.Errorf("nil keychain: %q", c.Token)
	}
}

func TestLoadOtherServerGetsNoSavedToken(t *testing.T) {
	kc := memKeychain{"https://b.example.com": "kc-pat", "https://other.example.com": "other-kc"}
	other := map[string]string{"BITBUCKET_URL": "https://other.example.com"}
	// keychain token of the saved server
	if c := loadWith(t, `{"url":"https://b.example.com","token_in_keychain":true}`, kc, other); c.Token != "" || c.TokenFrom != "" {
		t.Errorf("keychain: %q from %q", c.Token, c.TokenFrom)
	}
	// file token of the saved server
	if c := loadWith(t, `{"url":"https://b.example.com","token":"ft"}`, kc, other); c.Token != "" || c.TokenFrom != "" {
		t.Errorf("file: %q from %q", c.Token, c.TokenFrom)
	}
	// the env token for the other server still works
	other["BITBUCKET_TOKEN"] = "env"
	if c := loadWith(t, `{"url":"https://b.example.com","token":"ft"}`, kc, other); c.Token != "env" || c.URL != "https://other.example.com" {
		t.Errorf("env: %+v", c)
	}
	// the same server spelled differently (case, default port, path, slash) keeps its token
	same := map[string]string{"BITBUCKET_URL": "HTTPS://B.example.com:443/git/"}
	if c := loadWith(t, `{"url":"https://b.example.com","token_in_keychain":true}`, kc, same); c.Token != "kc-pat" {
		t.Errorf("same server: %q", c.Token)
	}
	// a saved token with no saved URL belongs to no server: never sent to an env URL
	if c := loadWith(t, `{"token":"ft"}`, kc, map[string]string{"BITBUCKET_URL": "https://other.example.com"}); c.Token != "" {
		t.Errorf("no saved url: %q", c.Token)
	}
	// TLS exceptions saved for one server do not carry over to another
	tls := `{"url":"https://b.example.com","token":"ft","insecure":true,"ca_file":"/x.pem"}`
	if c := loadWith(t, tls, kc, other); c.Insecure || c.CAFile != "" {
		t.Errorf("other server: insecure %v ca %q", c.Insecure, c.CAFile)
	}
	if c := loadWith(t, tls, kc, nil); !c.Insecure || c.CAFile != "/x.pem" {
		t.Errorf("same server: insecure %v ca %q", c.Insecure, c.CAFile)
	}
}

func TestLoadWithOptions(t *testing.T) {
	kc := memKeychain{"https://b.example.com": "kc-pat"}
	t.Setenv("BITBUCKET_URL", "")
	t.Setenv("BITBUCKET_TOKEN", "")
	p := filepath.Join(t.TempDir(), "config.json")
	os.WriteFile(p, []byte(`{"url":"https://b.example.com","token_in_keychain":true}`), 0o600)
	t.Setenv("BITBUCKET_CONFIG", p)
	Keychain = kc
	t.Cleanup(func() { Keychain = nil })
	if c, _ := LoadWith(Opts{NoKeychain: true}); c.Token != "" {
		t.Errorf("NoKeychain: %q", c.Token)
	}
	if c, _ := LoadWith(Opts{URL: "https://other.example.com"}); c.Token != "" || c.URL != "https://other.example.com" {
		t.Errorf("URL override: %+v", c)
	}
}

func TestSaveIsPrivateAndNeverPersistsSources(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "config.json")
	t.Setenv("BITBUCKET_CONFIG", p)
	if _, err := Save(&Config{URL: "https://b.example.com", TokenInKeychain: true, TokenFrom: "keychain (bitbucket-cli)"}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), `"token_in_keychain": true`) || strings.Contains(string(data), "keychain (") {
		t.Errorf("saved: %s", data)
	}
}

// fakeSecurity writes a stand-in for /usr/bin/security that records its argv
// and stdin, and answers find-generic-password with findOut/findExit.
func fakeSecurity(t *testing.T, findOut string, findExit int) (Security, string) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "security")
	os.WriteFile(script, []byte(`#!/bin/sh
echo "$*" >> "`+dir+`/argv"
if [ "$1" = "-i" ]; then cat >> "`+dir+`/stdin"; exit 0; fi
if [ "$1" = "find-generic-password" ]; then printf '%s\n' '`+findOut+`'; exit `+strconv.Itoa(findExit)+`; fi
exit 0
`), 0o700)
	return Security{Path: script}, dir
}

func TestSecuritySetPassesTokenOnStdin(t *testing.T) {
	s, dir := fakeSecurity(t, `SE"KR\IT`, 0)
	if err := s.Set("https://b.example.com", `SE"KR\IT`); err != nil {
		t.Fatal(err)
	}
	argv, _ := os.ReadFile(filepath.Join(dir, "argv"))
	stdin, _ := os.ReadFile(filepath.Join(dir, "stdin"))
	if strings.Contains(string(argv), "KR") {
		t.Errorf("token in argv: %q", argv)
	}
	if want := `add-generic-password -U -s bitbucket-cli -a "https://b.example.com" -l "bitbucket-cli token" -w "SE\"KR\\IT"` + "\n"; string(stdin) != want {
		t.Errorf("stdin = %q, want %q", stdin, want)
	}
}

func TestSecuritySetDetectsSilentFailure(t *testing.T) {
	s, _ := fakeSecurity(t, "", 44) // -i "succeeded", but nothing was stored
	if err := s.Set("https://b.example.com", "pat"); err == nil {
		t.Fatal("want an error")
	}
	if err := s.Set("https://b.example.com", "a\nb"); err == nil {
		t.Fatal("line break: want an error")
	}
}

func TestSecurityGetAndDelete(t *testing.T) {
	s, _ := fakeSecurity(t, "", 44)
	if _, err := s.Get("https://b.example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
	if err := s.Delete("https://b.example.com"); err != nil {
		t.Errorf("delete: %v", err)
	}
	s, _ = fakeSecurity(t, "pat", 0)
	if got, err := s.Get("https://b.example.com"); err != nil || got != "pat" {
		t.Errorf("got %q, %v", got, err)
	}
}
