package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/releaseassets"
)

const fixtureCommit = "0123456789abcdef0123456789abcdef01234567"

func writeFixtureFile(t *testing.T, root, name string, payload []byte) {
	t.Helper()
	filename := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, payload, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fixtureRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, payload := range map[string]string{
		"web/console/index.html":    "<html>release</html>",
		"web/console/assets/app.js": "verified",
		"web/auth/index.html":       "login",
		"console/src/main.ts":       "export const version = 1",
		"console/index.html":        "<div id=root></div>",
		"console/package.json":      "{}",
		"console/package-lock.json": "{}",
	} {
		writeFixtureFile(t, root, name, []byte(payload))
	}
	return root
}

func execute(t *testing.T, args ...string) string {
	t.Helper()
	var output bytes.Buffer
	if err := run(args, &output); err != nil {
		t.Fatalf("command %v failed: %v", args, err)
	}
	return output.String()
}

func fixtureManifest(t *testing.T, root string) releaseassets.Manifest {
	t.Helper()
	execute(t, "create", "-root", root, "-commit", fixtureCommit)
	manifest, err := releaseassets.ReadManifest(os.DirFS(filepath.Join(root, "web")))
	if err != nil {
		t.Fatal(err)
	}
	return manifest
}

func TestG02CLIRejectsStaleSourceEvenWhenGeneratedFilesAreUnchanged(t *testing.T) {
	root := fixtureRoot(t)
	fixtureManifest(t, root)
	execute(t, "verify", "-root", root, "-commit", fixtureCommit)
	writeFixtureFile(t, root, "console/src/main.ts", []byte("export const version = 2"))
	if err := run([]string{"verify", "-root", root, "-commit", fixtureCommit}, &bytes.Buffer{}); err == nil {
		t.Fatal("stale generated files passed release verification")
	}
}

func TestG02CLIRejectsChangedWebAndWrongCheckout(t *testing.T) {
	for _, change := range []string{"web", "commit"} {
		t.Run(change, func(t *testing.T) {
			root := fixtureRoot(t)
			fixtureManifest(t, root)
			commit := fixtureCommit
			if change == "web" {
				writeFixtureFile(t, root, "web/console/assets/stale.js", []byte("stale"))
			} else {
				commit = strings.Repeat("f", 40)
			}
			if err := run([]string{"verify", "-root", root, "-commit", commit}, &bytes.Buffer{}); err == nil {
				t.Fatal("mismatched validated release was accepted")
			}
		})
	}
}

func fixtureReport(t *testing.T, root, goos, goarch string) releaseassets.Report {
	t.Helper()
	report, err := releaseassets.Inspect(os.DirFS(filepath.Join(root, "web")), releaseassets.Identity{
		Version: "v1.2.3", Commit: fixtureCommit, GOOS: goos, GOARCH: goarch,
	})
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("final executable fixture"))
	report.BinarySHA256 = hex.EncodeToString(digest[:])
	return report
}

func attestArgs(root, filename, goos, goarch string) []string {
	binary := filepath.Join(root, "dist", filename)
	return []string{"attest", "-manifest", filepath.Join(root, "web", releaseassets.ManifestName),
		"-binary", binary, "-report", binary + ".report.json", "-output", binary + ".assets.json",
		"-commit", fixtureCommit, "-version", "v1.2.3", "-goos", goos, "-goarch", goarch}
}

func TestG02AttestationRejectsWrongActualReportIdentityAndDigest(t *testing.T) {
	for _, change := range []string{"version", "commit", "goos", "goarch", "digest", "files", "missing-report", "wrong-name"} {
		t.Run(change, func(t *testing.T) {
			root := fixtureRoot(t)
			fixtureManifest(t, root)
			report := fixtureReport(t, root, "windows", "amd64")
			filename := "pivotflow-windows-amd64.exe"
			switch change {
			case "version":
				report.Identity.Version = "v1.2.2"
			case "commit":
				report.Identity.Commit = strings.Repeat("f", 40)
			case "goos":
				report.Identity.GOOS = "linux"
			case "goarch":
				report.Identity.GOARCH = "arm64"
			case "digest":
				report.ManifestSHA256 = strings.Repeat("0", 64)
			case "files":
				report.Manifest.Files[0].SHA256 = strings.Repeat("0", 64)
			case "wrong-name":
				filename = "pivotflow-linux-amd64"
			}
			payload, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			writeFixtureFile(t, root, "dist/"+filename, []byte("final executable fixture"))
			if change != "missing-report" {
				writeFixtureFile(t, root, "dist/"+filename+".report.json", payload)
			}
			if err := run(attestArgs(root, filename, "windows", "amd64"), &bytes.Buffer{}); err == nil {
				t.Fatal("unverified executable report was accepted")
			}
			if _, err := os.Stat(filepath.Join(root, "dist", filename+".assets.json")); !os.IsNotExist(err) {
				t.Fatalf("failed verification still wrote an attestation: %v", err)
			}
		})
	}
}

var fixturePlatforms = []struct{ goos, goarch, filename string }{
	{"darwin", "amd64", "pivotflow-darwin-amd64"},
	{"darwin", "arm64", "pivotflow-darwin-arm64"},
	{"linux", "amd64", "pivotflow-linux-amd64"},
	{"linux", "arm64", "pivotflow-linux-arm64"},
	{"windows", "amd64", "pivotflow-windows-amd64.exe"},
}

func prepareDist(t *testing.T, root string) {
	t.Helper()
	fixtureManifest(t, root)
	for _, platform := range fixturePlatforms {
		report := fixtureReport(t, root, platform.goos, platform.goarch)
		digest := sha256.Sum256([]byte("executable " + platform.filename))
		report.BinarySHA256 = hex.EncodeToString(digest[:])
		payload, err := json.Marshal(report)
		if err != nil {
			t.Fatal(err)
		}
		writeFixtureFile(t, root, "dist/"+platform.filename, []byte("executable "+platform.filename))
		writeFixtureFile(t, root, "dist/"+platform.filename+".report.json", payload)
		execute(t, attestArgs(root, platform.filename, platform.goos, platform.goarch)...)
		if err := os.Remove(filepath.Join(root, "dist", platform.filename+".report.json")); err != nil {
			t.Fatal(err)
		}
	}
}

func verifyDistArgs(root string) []string {
	return []string{"verify-dist", "-dist", filepath.Join(root, "dist"), "-manifest", filepath.Join(root, "web", releaseassets.ManifestName),
		"-commit", fixtureCommit, "-version", "v1.2.3"}
}

func TestG02FinalDistributionAcceptsOnlyCompleteUnchangedVerifiedBinaries(t *testing.T) {
	root := fixtureRoot(t)
	prepareDist(t, root)
	execute(t, verifyDistArgs(root)...)
}

func TestG02FinalDistributionRejectsSwappedOrIncompleteBinaries(t *testing.T) {
	for _, change := range []string{"swapped", "missing-binary", "missing-attestation", "extra", "wrong-attestation", "trailing-json"} {
		t.Run(change, func(t *testing.T) {
			root := fixtureRoot(t)
			prepareDist(t, root)
			filename := "dist/pivotflow-linux-amd64"
			switch change {
			case "swapped":
				writeFixtureFile(t, root, filename, []byte("unverified replacement"))
			case "missing-binary":
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(filename))); err != nil {
					t.Fatal(err)
				}
			case "missing-attestation":
				if err := os.Remove(filepath.Join(root, filepath.FromSlash(filename+".assets.json"))); err != nil {
					t.Fatal(err)
				}
			case "extra":
				writeFixtureFile(t, root, "dist/pivotflow-unknown", []byte("unverified"))
			case "wrong-attestation":
				payload, err := os.ReadFile(filepath.Join(root, "dist/pivotflow-linux-arm64.assets.json"))
				if err != nil {
					t.Fatal(err)
				}
				writeFixtureFile(t, root, filename+".assets.json", payload)
			case "trailing-json":
				payload, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(filename+".assets.json")))
				if err != nil {
					t.Fatal(err)
				}
				writeFixtureFile(t, root, filename+".assets.json", append(payload, []byte(" {}")...))
			}
			if err := run(verifyDistArgs(root), &bytes.Buffer{}); err == nil {
				t.Fatal("unverified distribution was accepted for publishing")
			}
		})
	}
}

func TestG02CLIRejectsUnknownCommandsAndIncompleteArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"create"}, {"attest"}, {"verify-dist"}, {"verify", "-unknown"}} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Fatalf("invalid command was accepted: %v", args)
		}
	}
}

func TestG02AttestationRejectsBinaryReplacementBeforeAttestation(t *testing.T) {
	root := fixtureRoot(t)
	fixtureManifest(t, root)
	filename := "pivotflow-windows-amd64.exe"
	report := fixtureReport(t, root, "windows", "amd64")
	payload, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, root, "dist/"+filename+".report.json", payload)
	writeFixtureFile(t, root, "dist/"+filename, []byte("executable was replaced AFTER inspection but BEFORE attestation"))
	if err := run(attestArgs(root, filename, "windows", "amd64"), &bytes.Buffer{}); err == nil {
		t.Fatal("report for the previous executable attested its replacement")
	}
}
