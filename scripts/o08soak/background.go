package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

func launchDetachedCommand(args []string) error {
	separator := -1
	for index, argument := range args {
		if argument == "--" {
			separator = index
			break
		}
	}
	if separator < 0 {
		return errors.New("detached launch requires -- before the soak arguments")
	}
	flags := flag.NewFlagSet("launch-detached", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	recordPath := flags.String("record", "", "new process identity record")
	stdoutPath := flags.String("stdout", "", "new runner standard output log")
	stderrPath := flags.String("stderr", "", "new runner standard error log")
	directory := flags.String("directory", "", "repository working directory")
	if err := flags.Parse(args[:separator]); err != nil {
		return err
	}
	if flags.NArg() != 0 || *recordPath == "" || *stdoutPath == "" || *stderrPath == "" || *directory == "" {
		return errors.New("detached launch requires record, stdout, stderr and directory paths")
	}
	childArgs := args[separator+1:]
	opts, err := parseOptions(childArgs)
	if err != nil {
		return err
	}
	if opts.List || opts.Status != "" || !filepath.IsAbs(opts.Output) {
		return errors.New("detached launch requires an explicit absolute soak output directory")
	}
	if _, err := os.Lstat(opts.Output); err == nil || !errors.Is(err, os.ErrNotExist) {
		return errors.New("detached soak output directory must not exist")
	}
	module, err := os.ReadFile(filepath.Join(*directory, "go.mod"))
	if err != nil || !strings.Contains(string(module), "module "+modulePath) {
		return errors.New("detached working directory must be the PivotFlow repository root")
	}
	if err := os.MkdirAll(filepath.Join(filepath.Dir(*recordPath), "home"), 0o700); err != nil {
		return err
	}
	record, err := os.OpenFile(*recordPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err := record.Close(); err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(*recordPath)
		}
	}()
	stdout, err := os.OpenFile(*stdoutPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = stdout.Close() }()
	stderr, err := os.OpenFile(*stderrPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() { _ = stderr.Close() }()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(executable, childArgs...)
	command.Dir = *directory
	command.Stdout, command.Stderr = stdout, stderr
	command.Env = detachedEnvironment(os.Environ(), filepath.Join(filepath.Dir(*recordPath), "home"))
	if opts.ServiceBinary == "" && os.Getenv("GOMODCACHE") == "" {
		resolveCache := exec.Command("go", "env", "GOMODCACHE")
		resolveCache.Dir = *directory
		resolveCache.Env = append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "GOENV=off", "GOWORK=off", "GOFLAGS=")
		cache, err := resolveCache.Output()
		if err != nil {
			return fmt.Errorf("resolve offline Go module cache: %w", err)
		}
		path := strings.TrimSpace(string(cache))
		if !filepath.IsAbs(path) {
			return errors.New("offline Go module cache must be an absolute path")
		}
		command.Env = append(command.Env, "GOMODCACHE="+path)
	}
	if err := startBackgroundCommand(command); err != nil {
		return fmt.Errorf("start detached soak (host must allow process breakaway): %w", err)
	}
	defer func() {
		if !committed {
			_ = command.Process.Kill()
			_ = command.Wait()
		}
	}()
	started, err := processStartedAt(command.Process.Pid)
	if err != nil {
		return err
	}
	inJob, err := processJobMembership(command.Process.Pid)
	if err != nil {
		return fmt.Errorf("inspect runner job membership: %w", err)
	}
	identity := detachedProcessInfo{PID: command.Process.Pid, StartedAt: started, InJob: inJob}
	if err := writeJSONAtomic(*recordPath, identity); err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(identity); err != nil {
		return err
	}
	if err := command.Process.Release(); err != nil {
		return fmt.Errorf("release detached process handle: %w", err)
	}
	committed = true
	return nil
}

func detachedEnvironment(current []string, home string) []string {
	allowed := map[string]bool{
		"PATH": true, "PATHEXT": true, "SYSTEMROOT": true, "WINDIR": true, "COMSPEC": true,
		"SYSTEMDRIVE": true, "PROGRAMFILES": true, "PROGRAMFILES(X86)": true, "PROGRAMDATA": true,
		"TEMP": true, "TMP": true, "TMPDIR": true, "GOCACHE": true, "GOMODCACHE": true, "GOTMPDIR": true,
	}
	result := make([]string, 0, len(allowed)+10)
	for _, setting := range current {
		name, _, ok := strings.Cut(setting, "=")
		if ok && allowed[strings.ToUpper(name)] {
			result = append(result, setting)
		}
	}
	result = append(result,
		"HOME="+home,
		"GOPROXY=off",
		"GOSUMDB=off",
		"GOTOOLCHAIN=local",
		"GOENV=off",
		"GOWORK=off",
		"GOFLAGS=",
		"CGO_ENABLED=0",
		"TZ=UTC",
	)
	if runtime.GOOS == "windows" {
		result = append(result,
			"USERPROFILE="+home,
			"APPDATA="+filepath.Join(home, "AppData", "Roaming"),
			"LOCALAPPDATA="+filepath.Join(home, "AppData", "Local"),
		)
		if currentUser, err := user.Current(); err == nil && currentUser.Username != "" {
			result = append(result, "USERNAME="+currentUser.Username)
		}
	} else {
		result = append(result, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"))
	}
	return result
}
