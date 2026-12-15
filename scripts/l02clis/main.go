package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const modulePath = "github.com/yzgolden86/PivotFlow"

type options struct {
	Output        string
	ServiceBinary string
	CodexBinary   string
	ClaudeBinary  string
	CodexACP      string
	ACPSDK        string
	CodexPath     string
	ACPScript     string
	CaseTimeout   time.Duration
	Cases         string
}

func parseOptions(args []string) (options, error) {
	var parsed options
	flags := flag.NewFlagSet("l02-cli-matrix", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&parsed.Output, "output", "", "new evidence directory")
	flags.StringVar(&parsed.ServiceBinary, "service-binary", "", "fixed PivotFlow executable; omitted means build once")
	flags.StringVar(&parsed.CodexBinary, "codex", "codex", "Codex CLI executable")
	flags.StringVar(&parsed.ClaudeBinary, "claude", "claude", "Claude CLI executable")
	flags.StringVar(&parsed.CodexACP, "codex-acp", "", "path to the codex-acp dist/index.js")
	flags.StringVar(&parsed.ACPSDK, "acp-sdk", "", "path to the ACP SDK stable acp.js")
	flags.StringVar(&parsed.CodexPath, "codex-path", "", "fixed Codex executable used by codex-acp")
	flags.StringVar(&parsed.ACPScript, "acp-script", "", "path to the ACP client script")
	flags.DurationVar(&parsed.CaseTimeout, "case-timeout", 3*time.Minute, "per-case timeout")
	flags.StringVar(&parsed.Cases, "cases", "", "comma-separated case names; empty means the default matrix")
	if err := flags.Parse(args); err != nil {
		return parsed, err
	}
	if flags.NArg() != 0 {
		return parsed, errors.New("no positional arguments are accepted")
	}
	if parsed.CaseTimeout < 30*time.Second || parsed.CaseTimeout > 30*time.Minute {
		return parsed, errors.New("case-timeout must be between 30s and 30m")
	}
	return parsed, nil
}

func resolveOutput(root, requested string, now time.Time) (string, error) {
	if strings.TrimSpace(requested) == "" {
		requested = filepath.Join(
			root,
			"docs",
			"research",
			now.UTC().Format("2006-01-02"),
			"l02-cli-matrix",
			"run-"+now.UTC().Format("20060102T150405Z"),
		)
	} else if !filepath.IsAbs(requested) {
		requested = filepath.Join(root, requested)
	}
	absolute, err := filepath.Abs(requested)
	if err != nil {
		return "", err
	}
	return absolute, nil
}

func main() {
	log.SetFlags(log.LstdFlags | log.LUTC | log.Lmicroseconds)
	if len(os.Args) > 1 && os.Args[1] == "--child-broker" {
		os.Exit(runChildBroker(os.Args[2:]))
	}
	parsed, err := parseOptions(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	parsed.Output, err = resolveOutput(root, parsed.Output, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	module, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.Contains(string(module), "module "+modulePath) {
		fmt.Fprintln(os.Stderr, "run from the PivotFlow repository root")
		os.Exit(2)
	}
	if err := prepareOutput(parsed.Output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := runMatrix(root, parsed); err != nil {
		fmt.Fprintln(os.Stderr, "L02_CLI_MATRIX_ERROR="+err.Error())
		os.Exit(1)
	}
	fmt.Println("L02_CLI_MATRIX_REPORT=" + filepath.Join(parsed.Output, "report.json"))
}

func prepareOutput(output string) error {
	entries, err := os.ReadDir(output)
	if err == nil && len(entries) != 0 {
		return fmt.Errorf("output directory is not empty: %s", output)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, directory := range []string{"", "cases", "data", "logs", "upstream"} {
		if err := os.MkdirAll(filepath.Join(output, directory), 0o700); err != nil {
			return err
		}
	}
	return nil
}
