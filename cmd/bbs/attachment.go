package main

import (
	"encoding/json"
	"errors"
	"fmt"
	iofs "io/fs"
	"mime"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/paulochang/bitbucket-cli/internal/client"
)

func init() {
	register(cmd{name: "attachment", order: 75, usage: "attachment get [PROJ/repo] ID|attachment:REPO_ID/ID [--lines A:B] [-n|--numbers] [-o FILE | --output FILE] [-f|--force]   a PR comment attachment (a link pasted from comment text must match the repo); binary prints (binary, N bytes); --raw = the file bytes as sent; --output saves it (mode 0600), --force replaces; --json: id, repo, contentType, size, name, content|binary|path", run: attachmentMain})
}

func attachmentMain(args []string) error {
	return dispatch("attachment", subs{"get": attachmentGet}, args)
}

var (
	attachIDRe = regexp.MustCompile(`^[0-9]+$`)
	// attachLinkRe takes the link as copied from comment text: attachment:R/ID,
	// with a trailing ")" or inside [name](...) / ![name](...).
	attachLinkRe = regexp.MustCompile(`^(?:!?\[[^\]]*\]\()?attachment:([0-9]+)/([0-9]+)\)?$`)
)

// maxIDDigits keeps an id inside int64 whatever the leading zeros.
const maxIDDigits = 18

// normID drops leading zeros ("007" -> "7") and refuses a number too long to be an id.
func normID(s string) (string, error) {
	s = strings.TrimLeft(s, "0")
	if s == "" {
		s = "0"
	}
	if len(s) > maxIDDigits {
		return "", usageError("attachment get: id " + s + " is too long (max 18 digits)")
	}
	return s, nil
}

// parseAttachmentID accepts 21673, the link form attachment:2037/21673 or the
// markdown forms of it, and returns the normalised attachment id and, for a link,
// the normalised repository id ("" otherwise).
func parseAttachmentID(s string) (id, repoID string, err error) {
	if attachIDRe.MatchString(s) {
		id, err = normID(s)
		return id, "", err
	}
	if m := attachLinkRe.FindStringSubmatch(s); m != nil {
		if repoID, err = normID(m[1]); err != nil {
			return "", "", err
		}
		id, err = normID(m[2])
		return id, repoID, err
	}
	return "", "", usageError(fmt.Sprintf("attachment get: bad attachment id %q (want a number or attachment:REPO_ID/ID)", s))
}

func attachmentGet(args []string) error {
	fs, c := newFlags("attachment get")
	lines := fs.String("lines", "", "only lines A:B (1-based, inclusive; A: or :B allowed)")
	var num, force bool
	var out string
	fs.BoolVar(&num, "n", false, "short for --numbers")
	fs.BoolVar(&num, "numbers", false, "prefix line numbers")
	fs.StringVar(&out, "o", "", "short for --output")
	fs.StringVar(&out, "output", "", "write the file to FILE instead of printing it")
	fs.BoolVar(&force, "f", false, "short for --force")
	fs.BoolVar(&force, "force", false, "with --output: replace an existing FILE")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	raw := c.raw // c.client() turns --raw into --json
	if len(pos) == 0 {
		return usageError("attachment get: missing attachment id")
	}
	id, linkRepo, err := parseAttachmentID(pos[len(pos)-1])
	if err != nil {
		return err
	}
	r, _, err := repoOf(pos, 1)
	if err != nil {
		return err
	}
	lo, hi := 0, 0
	if *lines != "" {
		if lo, hi, err = parseLines(*lines); err != nil {
			return err
		}
	}
	if raw && (out != "" || *lines != "" || num) {
		return usageError("attachment get: --raw prints the file as the server sent it; it can't be combined with --output, --lines or --numbers")
	}
	if out != "" {
		if *lines != "" || num {
			return usageError("attachment get: --output saves the whole file; it can't be combined with --lines or --numbers")
		}
		if err := checkOutputPath(out, force); err != nil {
			return err
		}
	} else if force {
		return usageError("attachment get: --force only applies with --output")
	}
	cl, err := c.client()
	if err != nil {
		return err
	}
	if linkRepo != "" {
		if err := checkLinkRepo(cl, r, linkRepo); err != nil {
			return err
		}
	}
	data, hdr, err := cl.GetBytes(r.base()+"/attachments/"+id, url.Values{})
	if err != nil {
		return err
	}
	text := string(data)
	meta := map[string]any{"id": mustAtoi(id), "repo": r.proj + "/" + r.slug, "contentType": hdr.Get("Content-Type"), "size": len(data)}
	if _, params, perr := mime.ParseMediaType(hdr.Get("Content-Disposition")); perr == nil && params["filename"] != "" {
		meta["name"] = params["filename"]
	}
	if raw { // the server's data: the body bytes, unchanged
		_, err = os.Stdout.Write(data)
		return err
	}
	structured := c.json
	if out != "" {
		if err := writeFileAtomic(out, data, force); err != nil {
			return err
		}
		if structured {
			meta["path"] = out
			return writeJSON(meta)
		}
		fmt.Printf("wrote %s (%d bytes)\n", out, len(data))
		return nil
	}
	if isBinary(text) {
		if structured {
			meta["binary"] = true
			return writeJSON(meta)
		}
		fmt.Printf("(binary, %d bytes)\n", len(data))
		return nil
	}
	if *lines != "" || num {
		if lo == 0 {
			lo = 1
		}
		if n := countLines(text); *lines != "" && lo > n {
			notice := fmt.Sprintf("(file has %d lines)", n)
			text = ""
			if structured {
				fmt.Fprintln(os.Stderr, notice)
			} else {
				fmt.Println(notice)
				return nil
			}
		} else {
			text = sliceLines(text, lo, hi, num)
		}
	}
	if structured {
		meta["content"] = text
		return writeJSON(meta)
	}
	_, err = os.Stdout.WriteString(text)
	return err
}

func mustAtoi(s string) int {
	n, _ := strconv.Atoi(s) // s is at most 18 digits (normID), so it always fits
	return n
}

// checkLinkRepo makes sure the repository id of an attachment:REPO_ID/ID link is
// the id of r, so the download never comes from another repository's numbering.
func checkLinkRepo(cl *client.Client, r repo, want string) error {
	var info struct {
		ID json.Number `json:"id"`
	}
	if err := cl.Get(r.base(), nil, &info); err != nil {
		return err
	}
	got := strings.TrimLeft(string(info.ID), "0")
	if got == "" {
		got = "0"
	}
	if got != want { // both sides are normalised numbers
		return fmt.Errorf("attachment link is for repository %s, but %s/%s is repository %s; pass the repo the comment is in", want, r.proj, r.slug, got)
	}
	return nil
}

// checkOutputPath fails before any request when FILE can't be written: its
// directory is missing, or it exists and --force is absent.
func checkOutputPath(path string, force bool) error {
	if path == "-" {
		return usageError("attachment get: --output - is not supported; use --raw to print the file bytes on stdout")
	}
	if strings.HasSuffix(path, "/") {
		return usageError("attachment get: --output needs a file name, got " + path)
	}
	if fi, err := os.Stat(filepath.Dir(path)); err != nil || !fi.IsDir() {
		return usageError("attachment get: the directory of " + path + " does not exist")
	}
	if fi, err := os.Stat(path); err == nil && fi.IsDir() {
		return usageError("attachment get: " + path + " is a directory; give a file name")
	}
	if _, err := os.Lstat(path); err == nil && !force {
		return usageError("attachment get: " + path + " exists (use --force to replace it)")
	}
	return nil
}

// writeFileAtomic writes data to a temp file next to path and moves it into
// place, so a failure leaves neither a partial file nor a temp file. Without
// force an existing path is an error, even one that appeared meanwhile.
func writeFileAtomic(path string, data []byte, force bool) (err error) {
	dir, _ := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, ".bbs-*.part") // short: a long base name can't overflow the 255-byte limit
	if err != nil {
		return err
	}
	closed := false
	defer func() {
		if err != nil && !closed {
			tmp.Close()
		}
		if err != nil || !force { // success without force moved a link; the temp name is still there
			os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	closed = true
	if err = tmp.Close(); err != nil {
		return err
	}
	if force {
		return os.Rename(tmp.Name(), path)
	}
	exists := usageError("attachment get: " + path + " exists (use --force to replace it)")
	switch lerr := os.Link(tmp.Name(), path); {
	case lerr == nil:
		return nil
	case errors.Is(lerr, iofs.ErrExist):
		return exists
	}
	// No hard links on this filesystem: check, then rename. This has a race (the
	// file can appear between the two), and is only reached where os.Link fails.
	if _, serr := os.Lstat(path); serr == nil {
		return exists
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return nil
}
