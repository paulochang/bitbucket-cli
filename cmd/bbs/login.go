package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
	"github.com/paulochang/bitbucket-cli/internal/config"
)

// These commands write local state only (config file, keychain), never the
// server, so they are not (write) commands and take no --apply.
func init() {
	register(cmd{name: "login", order: 5, usage: "login [--url URL] --token-stdin   verify the token on stdin, then save it (macOS keychain, else the config file) and the URL", run: loginMain})
	register(cmd{name: "check", order: 6, usage: "check [--url URL] [--token-stdin]   verify without saving: url, user, name, version, token (its source)", run: checkMain})
	register(cmd{name: "logout", order: 7, usage: "logout   delete the saved token (keychain and config file; the URL stays)", run: logoutMain})
}

// readTokenStdin reads a token from all of stdin, trimmed; empty is a usage
// error. A token is never taken from argv: bbs logs argv.
func readTokenStdin(name string) (string, error) {
	b, err := io.ReadAll(os.Stdin)
	if err != nil {
		return "", fmt.Errorf("reading the token from stdin: %w", err)
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return "", usageError(name + ": stdin is empty (pass the token on stdin)")
	}
	return t, nil
}

func loginMain(args []string) error {
	fs, c := newFlags("login")
	url := fs.String("url", "", "server base URL (default: BITBUCKET_URL, else the saved one)")
	stdin := fs.Bool("token-stdin", false, "read the token from stdin (required; a token never goes on the command line)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageError("login takes no arguments, got " + strings.Join(pos, " "))
	}
	if !*stdin {
		return usageError("login: --token-stdin is required (the token is read from stdin, never from argv)")
	}
	token, err := readTokenStdin("login")
	if err != nil {
		return err
	}
	saved, err := config.LoadFile()
	if err != nil {
		return err
	}
	// Verify with the file's TLS settings and the environment's, plus the flags.
	vcfg, err := config.LoadWith(config.Opts{URL: *url, NoKeychain: true})
	if err != nil {
		return err
	}
	if vcfg.URL == "" {
		return usageError("login: no URL (pass --url or set BITBUCKET_URL)")
	}
	if c.insecure {
		vcfg.Insecure = true
	}
	if c.caFile != "" {
		vcfg.CAFile = c.caFile
	}
	vcfg.Token, vcfg.TokenFrom, vcfg.TokenInKeychain = token, "stdin", false
	cl, err := client.New(vcfg)
	if err != nil {
		return err
	}
	u, err := currentUser(cl)
	if err != nil {
		return fmt.Errorf("login failed, nothing saved: %w", err)
	}

	// Save only what belongs in the file: never environment values.
	oldURL, oldInKC := saved.URL, saved.TokenInKeychain
	if oldURL != "" && !config.SameServer(oldURL, vcfg.URL) {
		// TLS exceptions made for the old server do not carry over (the
		// verification above already ran without them).
		saved.Insecure, saved.CAFile = false, ""
	}
	saved.URL = vcfg.URL
	if c.insecure {
		saved.Insecure = true
	}
	if c.caFile != "" {
		saved.CAFile = c.caFile
	}
	saved.Token, saved.TokenInKeychain = "", false
	where := ""
	if config.Keychain != nil {
		if err := config.Keychain.Set(config.Origin(saved.URL), token); err != nil {
			warn(fmt.Sprintf("%v; the token is saved in the config file instead", err))
		} else {
			saved.TokenInKeychain, where = true, "keychain"
		}
	}
	if !saved.TokenInKeychain {
		saved.Token = token
	}
	p, err := config.Save(saved)
	if err != nil {
		return err
	}
	if where == "" {
		where = p
	}
	// Only after a successful save: drop a keychain item the new settings no
	// longer use (another server, or a token that now lives in the file).
	if config.Keychain != nil && oldInKC && oldURL != "" &&
		(!saved.TokenInKeychain || !config.SameServer(oldURL, saved.URL)) {
		config.Keychain.Delete(config.Origin(oldURL))
	}
	fmt.Printf("logged in as %s at %s (token in %s)\n", str(u, "name"), saved.URL, where)
	return nil
}

func checkMain(args []string) error {
	fs, c := newFlags("check")
	url := fs.String("url", "", "server base URL (default: BITBUCKET_URL, else the saved one)")
	stdin := fs.Bool("token-stdin", false, "use the token read from stdin instead of the configured one")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usageError("check takes no arguments, got " + strings.Join(pos, " "))
	}
	token := ""
	if *stdin {
		if token, err = readTokenStdin("check"); err != nil {
			return err
		}
	}
	cfg, err := config.LoadWith(config.Opts{URL: *url, NoKeychain: *stdin})
	if err != nil {
		return err
	}
	if c.insecure {
		cfg.Insecure = true
	}
	if c.caFile != "" {
		cfg.CAFile = c.caFile
	}
	if *stdin {
		cfg.Token, cfg.TokenFrom = token, "stdin"
	}
	cl, err := client.New(cfg)
	if err != nil {
		return err
	}
	u, err := currentUser(cl)
	if err != nil {
		return err
	}
	var p map[string]any
	if err := cl.Get(client.API+"/application-properties", nil, &p); err != nil {
		return err
	}
	out := struct {
		URL         string `json:"url"`
		User        string `json:"user"`
		Name        string `json:"name"`
		Version     string `json:"version"`
		TokenSource string `json:"tokenSource"`
	}{cfg.URL, str(u, "name"), str(u, "displayName"), str(p, "version"), cfg.TokenFrom}
	if c.json {
		return writeJSON(out)
	}
	kv("url", out.URL, "user", out.User, "name", out.Name, "version", out.Version, "token", out.TokenSource)
	return nil
}

func logoutMain(args []string) error {
	fs, c := newFlags("logout")
	if err := noArgs(fs, args); err != nil {
		return err
	}
	cfg, err := config.LoadFile()
	if err != nil {
		return err
	}
	if cfg.Token == "" && !cfg.TokenInKeychain {
		return prNoop(c, "no saved login", nil)
	}
	if cfg.TokenInKeychain && cfg.URL != "" && config.Keychain != nil {
		// Before the file changes, so a failure can be retried.
		if err := config.Keychain.Delete(config.Origin(cfg.URL)); err != nil {
			return fmt.Errorf("deleting the keychain item: %w", err)
		}
	}
	cfg.Token, cfg.TokenInKeychain = "", false
	if _, err := config.Save(cfg); err != nil {
		return err
	}
	if cfg.URL != "" {
		fmt.Printf("logged out of %s\n", cfg.URL)
	} else {
		fmt.Println("logged out")
	}
	return nil
}
