package main

import "fmt"

// version is the release version. It must equal the VERSION file at the repo
// root (TestVersionFileAndChangelog); go:embed cannot reach a file outside
// cmd/bbs, and a constant survives `go install`, which an -ldflags value would not.
const version = "0.3.1"

func init() {
	register(cmd{name: "version", order: 12, usage: "version                       print the version and build revision", run: versionMain})
}

// versionLine is the one line `bbs --version` and `bbs version` print.
func versionLine() string { return fmt.Sprintf("bbs %s (%s)\n", version, buildRev()) }

func versionMain(args []string) error {
	fs, _ := newFlags("version")
	if err := noArgs(fs, args); err != nil {
		return err
	}
	fmt.Print(versionLine())
	return nil
}
