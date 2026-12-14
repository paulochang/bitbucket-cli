package main

import (
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paulochang/bitbucket-cli/internal/config"
)

// Every test in this package stays off the real macOS keychain: there is no
// store unless a test installs a fake. (An init func, not TestMain: the live and
// other opt-in suites, which have build tags, define their own TestMain.)
func init() { config.Keychain = nil }

type fakeKeychain map[string]string

func (f fakeKeychain) Get(server string) (string, error) {
	if t, ok := f[server]; ok {
		return t, nil
	}
	return "", config.ErrNotFound
}
func (f fakeKeychain) Set(server, token string) error { f[server] = token; return nil }
func (f fakeKeychain) Delete(server string) error     { delete(f, server); return nil }

type lockedKeychain struct{ fakeKeychain }

func (lockedKeychain) Set(string, string) error { return errors.New("keychain locked") }
func (lockedKeychain) Delete(string) error      { return errors.New("keychain locked") }

func useKeychain(t *testing.T, k config.KeychainStore) {
	t.Helper()
	config.Keychain = k
	t.Cleanup(func() { config.Keychain = nil })
}

// withStdin makes os.Stdin read s.
func withStdin(t *testing.T, s string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	w.WriteString(s)
	w.Close()
	old := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = old; r.Close() })
}

// authServer accepts only the bearer token good; any other request is anonymous
// (application-properties answers 200 without X-AUSERNAME, as the real server does).
func authServer(t *testing.T, good string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authed := r.Header.Get("Authorization") == "Bearer "+good
		switch r.URL.Path {
		case "/rest/api/1.0/application-properties":
			if authed {
				w.Header().Set("X-AUSERNAME", "alice.example")
			}
			w.Write([]byte(`{"version":"10.2.9"}`))
		case "/rest/api/1.0/users":
			w.Write([]byte(`{"isLastPage":true,"values":[{"name":"alice.example","slug":"alice.example","displayName":"Paulo Chang"}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// loginEnv clears the credentials env and points the config at a temp file.
func loginEnv(t *testing.T) string {
	t.Helper()
	noGitRepo(t)
	for _, k := range []string{"BITBUCKET_URL", "BITBUCKET_TOKEN", "BITBUCKET_INSECURE", "BITBUCKET_CA_FILE"} {
		t.Setenv(k, "")
	}
	p := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BITBUCKET_CONFIG", p)
	return p
}

func readCfg(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLoginSavesTokenInKeychain(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	kc := fakeKeychain{}
	useKeychain(t, kc)
	withStdin(t, "good\n")
	out, se, err := runBoth("login", "--url", srv.URL+"/", "--token-stdin")
	if err != nil || se != "" {
		t.Fatalf("%v %q", err, se)
	}
	if want := "logged in as alice.example at " + srv.URL + " (token in keychain)\n"; out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
	if kc[config.Origin(srv.URL)] != "good" {
		t.Errorf("keychain = %v", kc)
	}
	m := readCfg(t, p)
	if m["url"] != srv.URL || m["token_in_keychain"] != true || m["token"] != nil {
		t.Errorf("config = %v", m)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode())
	}
	// the saved login now works for check, from the keychain
	out, _, err = runBoth("check", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"url":"` + srv.URL + `","user":"alice.example","name":"Paulo Chang","version":"10.2.9","tokenSource":"keychain (bitbucket-cli)"}` + "\n"; out != want {
		t.Errorf("check = %q, want %q", out, want)
	}
}

func TestLoginMovesPlaintextTokenAndDefaultsToSavedURL(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "new")
	os.WriteFile(p, []byte(`{"url":"`+srv.URL+`","token":"old-plain"}`), 0o600)
	kc := fakeKeychain{}
	useKeychain(t, kc)
	withStdin(t, "  new  \n\n")
	if _, _, err := runBoth("login", "--token-stdin"); err != nil {
		t.Fatal(err)
	}
	m := readCfg(t, p)
	if m["token"] != nil || m["token_in_keychain"] != true || kc[config.Origin(srv.URL)] != "new" {
		t.Errorf("config = %v, keychain = %v", m, kc)
	}
}

func TestLoginFailureSavesNothing(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	kc := fakeKeychain{}
	useKeychain(t, kc)
	withStdin(t, "bad")
	out, _, err := runBoth("login", "--url", srv.URL, "--token-stdin")
	if err == nil || !strings.Contains(err.Error(), "nothing saved") || errors.As(err, new(usageError)) {
		t.Fatalf("err = %v", err)
	}
	if out != "" || len(kc) != 0 {
		t.Errorf("out %q, keychain %v", out, kc)
	}
	if _, err := os.Stat(p); err == nil {
		t.Error("config was written")
	}
}

func TestLoginKeychainFailureFallsBackToFile(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	useKeychain(t, lockedKeychain{fakeKeychain{}})
	withStdin(t, "good")
	out, se, err := runBoth("login", "--url", srv.URL, "--token-stdin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(se, "warning: keychain locked") {
		t.Errorf("stderr = %q", se)
	}
	if want := "logged in as alice.example at " + srv.URL + " (token in " + p + ")\n"; out != want {
		t.Errorf("out = %q, want %q", out, want)
	}
	if m := readCfg(t, p); m["token"] != "good" || m["token_in_keychain"] != nil {
		t.Errorf("config = %v", m)
	}
}

func TestLoginWithoutKeychainKeepsTokenInFile(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	withStdin(t, "good")
	out, se, err := runBoth("login", "--url", srv.URL, "--token-stdin")
	if err != nil || se != "" || !strings.HasSuffix(out, "(token in "+p+")\n") {
		t.Fatalf("%q %q %v", out, se, err)
	}
}

func TestLoginOtherServerDropsOldKeychainItem(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	os.WriteFile(p, []byte(`{"url":"https://old.example.com","token_in_keychain":true}`), 0o600)
	kc := fakeKeychain{"https://old.example.com": "old"}
	useKeychain(t, kc)
	withStdin(t, "good")
	if _, _, err := runBoth("login", "--url", srv.URL, "--token-stdin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := kc["https://old.example.com"]; ok || kc[config.Origin(srv.URL)] != "good" {
		t.Errorf("keychain = %v", kc)
	}
}

func TestLoginUsageErrors(t *testing.T) {
	loginEnv(t)
	srv := authServer(t, "good")
	useKeychain(t, fakeKeychain{})
	for _, c := range []struct {
		name  string
		stdin string
		args  []string
	}{
		{"no flag", "good", []string{"login", "--url", srv.URL}},
		{"empty stdin", "  \n", []string{"login", "--url", srv.URL, "--token-stdin"}},
		{"no url", "good", []string{"login", "--token-stdin"}},
		{"positional", "good", []string{"login", "x", "--token-stdin"}},
		{"token flag", "good", []string{"login", "--token", "good", "--url", srv.URL}},
	} {
		withStdin(t, c.stdin)
		_, _, err := runBoth(c.args...)
		if !errors.As(err, new(usageError)) {
			t.Errorf("%s: err = %v, want a usage error", c.name, err)
		}
	}
}

func TestCheckTextAndJSON(t *testing.T) {
	loginEnv(t)
	srv := authServer(t, "good")
	t.Setenv("BITBUCKET_URL", srv.URL)
	t.Setenv("BITBUCKET_TOKEN", "good")
	out, se, err := runBoth("check")
	want := "url: " + srv.URL + "\nuser: alice.example\nname: Paulo Chang\nversion: 10.2.9\ntoken: BITBUCKET_TOKEN\n"
	if err != nil || se != "" || out != want {
		t.Fatalf("%q %q %v", out, se, err)
	}
	out, _, err = runBoth("check", "--json")
	if want := `{"url":"` + srv.URL + `","user":"alice.example","name":"Paulo Chang","version":"10.2.9","tokenSource":"BITBUCKET_TOKEN"}` + "\n"; err != nil || out != want {
		t.Fatalf("%q %v", out, err)
	}
}

func TestCheckStdinTokenSavesNothing(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	kc := fakeKeychain{}
	useKeychain(t, kc)
	t.Setenv("BITBUCKET_TOKEN", "ignored-env")
	withStdin(t, "good\n")
	out, _, err := runBoth("check", "--url", srv.URL, "--token-stdin")
	if err != nil || !strings.HasSuffix(out, "token: stdin\n") {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := os.Stat(p); err == nil || len(kc) != 0 {
		t.Error("check saved something")
	}
	// a bad stdin token: error, nothing on stdout
	withStdin(t, "bad")
	out, _, err = runBoth("check", "--url", srv.URL, "--token-stdin", "--json")
	if err == nil || out != "" || !strings.Contains(err.Error(), "stdin") {
		t.Errorf("%q %v", out, err)
	}
	withStdin(t, "")
	if _, _, err = runBoth("check", "--url", srv.URL, "--token-stdin"); !errors.As(err, new(usageError)) {
		t.Errorf("empty stdin: %v", err)
	}
}

func TestCheckFileTokenAndOtherServer(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	os.WriteFile(p, []byte(`{"url":"`+srv.URL+`","token":"good"}`), 0o600)
	out, _, err := runBoth("check")
	if err != nil || !strings.HasSuffix(out, "token: "+p+"\n") {
		t.Fatalf("%q %v", out, err)
	}
	// --url for another server never sends the saved token
	other := authServer(t, "good")
	if _, _, err := runBoth("check", "--url", other.URL+"/x"); err == nil || !strings.Contains(err.Error(), "no credentials") {
		t.Errorf("err = %v", err)
	}
}

func TestCheckFailureIsAnError401NamesKeychain(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	os.WriteFile(p, []byte(`{"url":"`+srv.URL+`","token_in_keychain":true}`), 0o600)
	useKeychain(t, fakeKeychain{config.Origin(srv.URL): "stale"})
	out, _, err := runBoth("check")
	if err == nil || out != "" || !strings.Contains(err.Error(), "keychain (bitbucket-cli)") {
		t.Errorf("%q %v", out, err)
	}
}

func TestLogout(t *testing.T) {
	p := loginEnv(t)
	os.WriteFile(p, []byte(`{"url":"https://b.example.com","token_in_keychain":true,"insecure":true}`), 0o600)
	kc := fakeKeychain{"https://b.example.com": "tok", "https://other.example.com": "keep"}
	useKeychain(t, kc)
	out, se, err := runBoth("logout")
	if err != nil || se != "" || out != "logged out of https://b.example.com\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	m := readCfg(t, p)
	if m["url"] != "https://b.example.com" || m["token_in_keychain"] != nil || m["insecure"] != true {
		t.Errorf("config = %v", m)
	}
	if _, ok := kc["https://b.example.com"]; ok || kc["https://other.example.com"] != "keep" {
		t.Errorf("keychain = %v", kc)
	}
	// nothing left to do
	out, se, err = runBoth("logout")
	if err != nil || out != "" || se != "nothing to do: no saved login\n" {
		t.Errorf("%q %q %v", out, se, err)
	}
	// a plaintext token in the file goes too
	os.WriteFile(p, []byte(`{"url":"https://b.example.com","token":"plain"}`), 0o600)
	if _, _, err := runBoth("logout"); err != nil {
		t.Fatal(err)
	}
	if m := readCfg(t, p); m["token"] != nil {
		t.Errorf("config = %v", m)
	}
}

func TestLogoutKeychainFailureKeepsMarker(t *testing.T) {
	p := loginEnv(t)
	os.WriteFile(p, []byte(`{"url":"https://b.example.com","token_in_keychain":true}`), 0o600)
	useKeychain(t, lockedKeychain{fakeKeychain{}})
	if _, _, err := runBoth("logout"); err == nil {
		t.Fatal("want an error")
	}
	if m := readCfg(t, p); m["token_in_keychain"] != true {
		t.Errorf("config = %v", m)
	}
}

// -h never loads the config or touches the keychain.
func TestLoginHelpTouchesNothing(t *testing.T) {
	p := loginEnv(t)
	os.WriteFile(p, []byte(`{not json`), 0o600)
	useKeychain(t, panicKeychain{})
	for _, c := range []string{"login", "check", "logout"} {
		out, _, err := runBoth(c, "-h")
		if err != nil && !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s -h: %v", c, err)
		}
		if !strings.HasPrefix(out, c+" ") {
			t.Errorf("%s -h: %q", c, out)
		}
	}
}

type panicKeychain struct{}

func (panicKeychain) Get(string) (string, error) { panic("keychain touched") }
func (panicKeychain) Set(string, string) error   { panic("keychain touched") }
func (panicKeychain) Delete(string) error        { panic("keychain touched") }

func TestLogoutTokenWithoutURLAndFileOnlyToken(t *testing.T) {
	p := loginEnv(t)
	// a token but no URL is still a saved login
	os.WriteFile(p, []byte(`{"token":"plain"}`), 0o600)
	out, se, err := runBoth("logout")
	if err != nil || se != "" || out != "logged out\n" {
		t.Fatalf("%q %q %v", out, se, err)
	}
	if m := readCfg(t, p); m["token"] != nil {
		t.Errorf("config = %v", m)
	}
	// a file-only token is cleared without touching the keychain
	os.WriteFile(p, []byte(`{"url":"https://b.example.com","token":"plain"}`), 0o600)
	useKeychain(t, panicKeychain{})
	if _, _, err := runBoth("logout"); err != nil {
		t.Fatal(err)
	}
	if m := readCfg(t, p); m["token"] != nil || m["url"] != "https://b.example.com" {
		t.Errorf("config = %v", m)
	}
}

func TestLoginOtherServerDropsSavedTLSExceptions(t *testing.T) {
	p := loginEnv(t)
	srv := authServer(t, "good")
	os.WriteFile(p, []byte(`{"url":"https://old.example.com","insecure":true,"ca_file":"/old.pem"}`), 0o600)
	withStdin(t, "good")
	if _, _, err := runBoth("login", "--url", srv.URL, "--token-stdin"); err != nil {
		t.Fatal(err)
	}
	if m := readCfg(t, p); m["insecure"] != nil || m["ca_file"] != nil {
		t.Errorf("config = %v", m)
	}
	// the same server keeps them (the file is only read here, never opened, for a plain-http fake)
	os.WriteFile(p, []byte(`{"url":"`+srv.URL+`","insecure":true}`), 0o600)
	withStdin(t, "good")
	if _, _, err := runBoth("login", "--token-stdin"); err != nil {
		t.Fatal(err)
	}
	if m := readCfg(t, p); m["insecure"] != true {
		t.Errorf("config = %v", m)
	}
}

func TestNoCredentialsMessagePointsToLogin(t *testing.T) {
	loginEnv(t)
	t.Setenv("BITBUCKET_URL", "https://b.example.com")
	_, _, err := runBoth("check")
	if err == nil || err.Error() != "no credentials configured (run Bitbucket Setup or bbs login --token-stdin, or set BITBUCKET_TOKEN)" {
		t.Errorf("err = %v", err)
	}
}
