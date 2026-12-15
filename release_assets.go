package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"runtime"

	"github.com/yzgolden86/PivotFlow/internal/releaseassets"
	"github.com/yzgolden86/PivotFlow/internal/version"
)

func runReleaseAssetsCommand(args []string, web fs.FS, output io.Writer) (bool, int) {
	if len(args) == 0 || args[0] != "--verify-release-assets" {
		return false, 0
	}
	failure := func(message string) (bool, int) {
		_ = json.NewEncoder(output).Encode(map[string]string{"error": message})
		return true, 1
	}
	if len(args) != 1 {
		return failure("--verify-release-assets does not accept additional arguments")
	}
	assets, err := fs.Sub(web, "web")
	if err != nil {
		return failure(err.Error())
	}
	report, err := releaseassets.Inspect(assets, releaseassets.Identity{
		Version: version.Version, Commit: version.Commit, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH,
	})
	if err != nil {
		return failure(err.Error())
	}
	executable, err := os.Executable()
	if err != nil {
		return failure(err.Error())
	}
	report.BinarySHA256, err = releaseassets.BinaryDigest(executable)
	if err != nil {
		return failure(err.Error())
	}
	if err := json.NewEncoder(output).Encode(report); err != nil {
		return true, 1
	}
	return true, 0
}
