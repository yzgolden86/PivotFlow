package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/yzgolden86/PivotFlow/internal/releaseassets"
)

type platform struct {
	goos     string
	goarch   string
	filename string
}

var platforms = []platform{
	{"darwin", "amd64", "pivotflow-darwin-amd64"},
	{"darwin", "arm64", "pivotflow-darwin-arm64"},
	{"linux", "amd64", "pivotflow-linux-amd64"},
	{"linux", "arm64", "pivotflow-linux-arm64"},
	{"windows", "amd64", "pivotflow-windows-amd64.exe"},
}

type attestation struct {
	SchemaVersion int                  `json:"schema_version"`
	BinaryName    string               `json:"binary_name"`
	BinarySHA256  string               `json:"binary_sha256"`
	Report        releaseassets.Report `json:"report"`
}

func run(args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New("expected create, verify, attest or verify-dist")
	}
	command := args[0]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("root", ".", "repository root")
	commit := flags.String("commit", "", "expected full Git commit")
	version := flags.String("version", "", "expected release version")
	manifestPath := flags.String("manifest", "", "validated release manifest")
	binaryPath := flags.String("binary", "", "final executable")
	reportPath := flags.String("report", "", "actual executable report")
	outputPath := flags.String("output", "", "attestation destination")
	distPath := flags.String("dist", "", "distribution directory")
	goos := flags.String("goos", "", "expected executable OS")
	goarch := flags.String("goarch", "", "expected executable architecture")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional release verification arguments")
	}
	switch command {
	case "create":
		manifest, err := releaseassets.Create(os.DirFS(filepath.Join(*root, "web")), os.DirFS(filepath.Join(*root, "console")), *commit)
		if err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(*root, "web", releaseassets.ManifestName), manifest); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(manifest)
	case "verify":
		web := os.DirFS(filepath.Join(*root, "web"))
		manifest, err := releaseassets.ReadManifest(web)
		if err != nil {
			return err
		}
		if *commit == "" || manifest.SourceCommit != *commit {
			return errors.New("validated assets do not match the checked-out commit")
		}
		if err := releaseassets.Verify(web, manifest); err != nil {
			return err
		}
		if err := releaseassets.VerifySource(os.DirFS(filepath.Join(*root, "console")), manifest); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(map[string]bool{"verified": true})
	case "attest", "verify-dist":
		manifest, err := readManifest(*manifestPath)
		if err != nil {
			return err
		}
		if *commit == "" || manifest.SourceCommit != *commit || *version == "" {
			return errors.New("release verification requires the expected version and full source commit")
		}
		if command == "verify-dist" {
			if err := verifyDist(*distPath, manifest, *version, *commit); err != nil {
				return err
			}
			return json.NewEncoder(output).Encode(map[string]int{"verified_binaries": len(platforms)})
		}
		identity := releaseassets.Identity{Version: *version, Commit: *commit, GOOS: *goos, GOARCH: *goarch}
		if *binaryPath == "" || *reportPath == "" || *outputPath == "" || !matchesPlatform(filepath.Base(*binaryPath), identity) {
			return errors.New("attest requires a supported final binary name, platform, report and output")
		}
		var report releaseassets.Report
		if err := readJSON(*reportPath, &report); err != nil {
			return err
		}
		if err := verifyReport(report, manifest, identity); err != nil {
			return err
		}
		digest, err := releaseassets.BinaryDigest(*binaryPath)
		if err != nil {
			return err
		}
		if report.BinarySHA256 != digest {
			return errors.New("inspection report was produced by a different executable")
		}
		evidence := attestation{SchemaVersion: 1, BinaryName: filepath.Base(*binaryPath), BinarySHA256: digest, Report: report}
		if err := writeJSON(*outputPath, evidence); err != nil {
			return err
		}
		return json.NewEncoder(output).Encode(evidence)
	default:
		return fmt.Errorf("unknown release verification command: %s", command)
	}
}

func readManifest(name string) (releaseassets.Manifest, error) {
	var manifest releaseassets.Manifest
	if err := readJSON(name, &manifest); err != nil {
		return manifest, err
	}
	return manifest, releaseassets.Validate(manifest)
}

func readJSON(name string, destination any) error {
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 16*1024*1024 {
		return fmt.Errorf("release evidence is not a bounded non-empty regular file: %s", name)
	}
	payload, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	return releaseassets.Decode(payload, destination)
}

func writeJSON(name string, value any) error {
	payload, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(name, append(payload, '\n'), 0o600)
}

func verifyReport(report releaseassets.Report, manifest releaseassets.Manifest, identity releaseassets.Identity) error {
	expectedDigest, err := releaseassets.Digest(manifest)
	if err != nil {
		return err
	}
	reportedDigest, err := releaseassets.Digest(report.Manifest)
	if err != nil {
		return err
	}
	if report.Identity != identity || report.ManifestSHA256 != expectedDigest || reportedDigest != expectedDigest {
		return errors.New("actual executable report does not match the validated assets and expected release identity")
	}
	return nil
}

func matchesPlatform(name string, identity releaseassets.Identity) bool {
	for _, target := range platforms {
		if name == target.filename && identity.GOOS == target.goos && identity.GOARCH == target.goarch {
			return true
		}
	}
	return false
}

func verifyDist(directory string, manifest releaseassets.Manifest, version, commit string) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	allowed := make(map[string]bool, len(platforms)*2)
	for _, target := range platforms {
		allowed[target.filename] = true
		allowed[target.filename+".assets.json"] = true
	}
	if len(entries) != len(allowed) {
		return errors.New("distribution must contain exactly five verified binaries and their attestations")
	}
	for _, entry := range entries {
		if !allowed[entry.Name()] || !entry.Type().IsRegular() {
			return fmt.Errorf("unexpected distribution entry: %s", entry.Name())
		}
	}
	for _, target := range platforms {
		var evidence attestation
		name := filepath.Join(directory, target.filename)
		if err := readJSON(name+".assets.json", &evidence); err != nil {
			return err
		}
		if evidence.SchemaVersion != 1 || evidence.BinaryName != target.filename {
			return fmt.Errorf("incorrect binary attestation: %s", target.filename)
		}
		identity := releaseassets.Identity{Version: version, Commit: commit, GOOS: target.goos, GOARCH: target.goarch}
		if err := verifyReport(evidence.Report, manifest, identity); err != nil {
			return fmt.Errorf("%s: %w", target.filename, err)
		}
		digest, err := releaseassets.BinaryDigest(name)
		if err != nil {
			return err
		}
		if evidence.BinarySHA256 != digest || evidence.Report.BinarySHA256 != digest {
			return fmt.Errorf("verified binary has changed: %s", target.filename)
		}
	}
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
