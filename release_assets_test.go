package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yzgolden86/PivotFlow/internal/releaseassets"
	"github.com/yzgolden86/PivotFlow/internal/version"
)

func TestG02ReleaseCommandDoesNotHandleNormalOrMaintenanceStartup(t *testing.T) {
	for _, args := range [][]string{nil, {"--check"}, {"--migrate-only"}} {
		var output bytes.Buffer
		handled, exitCode := runReleaseAssetsCommand(args, fstest.MapFS{}, &output)
		if handled || exitCode != 0 || output.Len() != 0 {
			t.Fatalf("ordinary startup was intercepted: handled=%v exit=%d output=%q", handled, exitCode, output.String())
		}
	}
}

func TestG02ReleaseCommandFailsClosedWithoutEmbeddedEvidence(t *testing.T) {
	var output bytes.Buffer
	handled, exitCode := runReleaseAssetsCommand([]string{"--verify-release-assets"}, fstest.MapFS{}, &output)
	if !handled || exitCode == 0 || !strings.Contains(output.String(), "error") {
		t.Fatalf("missing embedded evidence was accepted: handled=%v exit=%d output=%q", handled, exitCode, output.String())
	}
}

func TestG02ReleaseCommandOutputsOnlyActualEmbeddedReport(t *testing.T) {
	commit := "0123456789abcdef0123456789abcdef01234567"
	previousVersion, previousCommit := version.Version, version.Commit
	version.Version, version.Commit = "v1.2.3", commit
	t.Cleanup(func() { version.Version, version.Commit = previousVersion, previousCommit })
	web := fstest.MapFS{
		"console/index.html":    {Data: []byte("entrypoint")},
		"console/assets/app.js": {Data: []byte("verified")},
	}
	source := fstest.MapFS{
		"src/main.ts":       {Data: []byte("source")},
		"index.html":        {Data: []byte("root")},
		"package.json":      {Data: []byte("{}")},
		"package-lock.json": {Data: []byte("{}")},
	}
	manifest, err := releaseassets.Create(web, source, commit)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	web[releaseassets.ManifestName] = &fstest.MapFile{Data: payload}
	embedded := fstest.MapFS{}
	for name, file := range web {
		embedded["web/"+name] = file
	}
	t.Setenv("SQLITE_PATH", "must-not-open.db")
	t.Setenv("MYSQL_DSN", "must-not-connect")
	var output bytes.Buffer
	handled, exitCode := runReleaseAssetsCommand([]string{"--verify-release-assets"}, embedded, &output)
	var report releaseassets.Report
	if err := json.Unmarshal(output.Bytes(), &report); err != nil {
		t.Fatalf("output was not a single JSON report: %s, %v", output.Bytes(), err)
	}
	if !handled || exitCode != 0 || report.Identity.Commit != commit || report.Identity.Version != "v1.2.3" {
		t.Fatalf("valid embedded inspection failed: handled=%v exit=%d report=%+v", handled, exitCode, report)
	}
	if report.Identity.GOOS == "" || report.Identity.GOARCH == "" {
		t.Fatalf("actual runtime platform was omitted: %+v", report)
	}
	var rawReport map[string]any
	if err := json.Unmarshal(output.Bytes(), &rawReport); err != nil {
		t.Fatal(err)
	}
	if digest, ok := rawReport["binary_sha256"].(string); !ok || len(digest) != 64 {
		t.Fatal("actual executable digest was omitted from its inspection report")
	}
	output.Reset()
	handled, exitCode = runReleaseAssetsCommand([]string{"--verify-release-assets", "--check"}, embedded, &output)
	if !handled || exitCode == 0 {
		t.Fatal("inspection accepted extra arguments which could trigger maintenance")
	}
}
