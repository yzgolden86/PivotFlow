package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/releaseassets"
)

func TestG02ImagePublicationOrder(test *testing.T) {
	workflow, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		test.Fatal(err)
	}
	remaining := strings.ReplaceAll(string(workflow), "\r\n", "\n")
	for _, marker := range []string{
		"\n  image-check:\n", `cmp "dist/pivotflow-linux-$TARGET_ARCH"`, "go run ./scripts/releaseassets attest",
		`docker image inspect --format '{{.Id}}'`, "docker save --output", "name: verified-image-${{ matrix.arch }}",
		"/pivotflow-image-${{ matrix.arch }}.id", "/image-assets-${{ matrix.arch }}.json",
		"\n  release:\n", "needs: [metadata, verify, build, image-check]", "image_digest: ${{ steps.images.outputs.digest }}",
		"pattern: verified-image-*", "go run ./scripts/releaseassets verify-dist", "id: images",
		"digest=$(bash .github/scripts/prepare-release-images.sh verify images dist)", `printf 'digest=%s\n' "$digest" >> "$GITHUB_OUTPUT"`,
		"uses: softprops/action-gh-release@", "\n  docker:\n", "needs: [metadata, image-check, release]", "pattern: verified-image-*",
		"IMAGE_DIGEST: ${{ needs.release.outputs.image_digest }}", `prepare-release-images.sh load images "$IMAGE_DIGEST"`,
		"uses: docker/login-action@", "for arch in amd64 arm64; do", "docker tag", "done", "for arch in amd64 arm64; do", "docker push",
	} {
		before, after, found := strings.Cut(remaining, marker)
		if !found || strings.Contains(before, "docker push") || strings.Contains(before, "uses: docker/login-action@") {
			test.Fatalf("missing or out of order release check: %s", marker)
		}
		remaining = after
	}
}

func TestG02ImageJobsUseMatchingDockerRunners(test *testing.T) {
	workflow, err := os.ReadFile(filepath.Join("..", "..", ".github", "workflows", "release.yml"))
	if err != nil {
		test.Fatal(err)
	}
	content := strings.ReplaceAll(string(workflow), "\r\n", "\n")
	_, imageJobs, found := strings.Cut(content, "\n  image-check:\n")
	if !found {
		test.Fatal("missing image-check job")
	}
	build, publish, _ := strings.Cut(imageJobs, "\n  release:\n")
	release, docker, _ := strings.Cut(publish, "\n  docker:\n")
	match := regexp.MustCompile(`(?m)^ +runner: (ubuntu-[0-9]+\.[0-9]+)-arm$`).FindStringSubmatch(build)
	if match == nil {
		test.Fatal("expected a pinned ARM64 runner")
	}
	for job, section := range map[string]string{"image-check": build, "release": release, "docker": docker} {
		key := "runs-on: "
		if job == "image-check" {
			key = "runner: "
		}
		if !strings.Contains(section, key+match[1]+"\n") {
			test.Errorf("%s must use %s to match the ARM64 Docker image store", job, match[1])
		}
	}
}

func TestG02ImageTransfer(test *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", ".github", "scripts", "prepare-release-images.sh"))
	if err != nil {
		test.Fatal(err)
	}
	bash := "bash"
	if runtime.GOOS == "windows" {
		git, err := exec.LookPath("git.exe")
		if err != nil {
			test.Skip("release workflow requires Git Bash")
		}
		bash = filepath.Join(filepath.Dir(filepath.Dir(git)), "bin", "bash.exe")
		if _, err := os.Stat(bash); err != nil {
			test.Skip("Git Bash unavailable")
		}
	}
	const fakeDocker = `fixture_root=$PWD
docker() {
  printf '%s\n' "$*" >> "$fixture_root/docker.log"
  case "$1" in
    load) [[ "$*" != *arm64* || "$FAILURE" != load ]] ;;
    image)
      arch=${!#}
      arch=${arch##*:}
      if [[ "$arch" == arm64 && "$FAILURE" == inspect ]]; then return 1; fi
      id=$(<"$fixture_root/images/pivotflow-image-$arch.id")
      if [[ "$arch" == arm64 && "$FAILURE" == identity ]]; then id=wrong; fi
      if [[ "$arch" == arm64 && "$FAILURE" == platform ]]; then arch=amd64; fi
      printf 'linux/%s %s\n' "$arch" "$id"
      ;;
    *) return 1 ;;
  esac
}
readonly -f docker
`
	const loads = "load --input pivotflow-image-amd64.tar\nload --input pivotflow-image-arm64.tar\n"
	const inspection = "image inspect --format {{.Os}}/{{.Architecture}} {{.Id}} pivotflow-verified:"
	const fullStage = loads + inspection + "amd64\n" + inspection + "arm64\n"
	const changed = "Downloaded images differ from the release verification"
	const mismatch = "Loaded image does not match verified linux/arm64 image"
	validDigest := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, scenario := range []struct{ failure, verifyError, loadError, calls string }{
		{"none", "", "", fullStage + fullStage},
		{"checksum", "Image checksum mismatch for arm64", "", ""},
		{"wrong-file", "Image checksum mismatch for arm64", "", ""},
		{"missing", "Missing or invalid image artifact image-assets-arm64.json", "", ""},
		{"missing-native", "Missing or invalid binary proof for arm64", "", ""},
		{"proof", "Image proof does not match the verified binary for arm64", "", ""},
		{"bad-id", "Invalid image ID for arm64", "", ""},
		{"load", "Failed to load image for arm64", "", loads},
		{"inspect", "Failed to inspect image for arm64", "", fullStage},
		{"identity", mismatch, "", fullStage},
		{"platform", mismatch, "", fullStage},
		{"replacement", "", changed, fullStage},
		{"changed-id", "", changed, fullStage},
		{"changed-proof", "", changed, fullStage},
		{"wrong-digest", "", changed, fullStage},
		{"bad-digest", "", "Invalid release image digest", fullStage},
		{"empty-digest", "", "Invalid release image digest", fullStage},
	} {
		failure := scenario.failure
		test.Run(failure, func(test *testing.T) {
			root := fixtureRoot(test)
			prepareDist(test, root)
			archive := func(arch, content string) {
				name := "pivotflow-image-" + arch + ".tar"
				writeFixtureFile(test, root, "images/"+name, []byte(content))
				writeFixtureFile(test, root, "images/"+name+".sha256", []byte(releaseassets.Hash([]byte(content))+"  "+name+"\n"))
			}
			for _, arch := range []string{"amd64", "arm64"} {
				archive(arch, arch)
				writeFixtureFile(test, root, "images/pivotflow-image-"+arch+".id", []byte("sha256:"+releaseassets.Hash([]byte(arch))+"\n"))
				proof, err := os.ReadFile(filepath.Join(root, "dist", "pivotflow-linux-"+arch+".assets.json"))
				if err != nil {
					test.Fatal(err)
				}
				writeFixtureFile(test, root, "images/image-assets-"+arch+".json", proof)
			}
			runStep := func(mode, reference, expectedError string) string {
				test.Helper()
				command := exec.CommandContext(test.Context(), bash, "--noprofile", "--norc", "-s", "--", mode, "images", reference)
				command.Dir = root
				command.Env = append(os.Environ(), "FAILURE="+failure)
				command.Stdin = strings.NewReader(fakeDocker + strings.ReplaceAll(string(script), "\r\n", "\n"))
				var diagnostics strings.Builder
				command.Stderr = &diagnostics
				output, err := command.Output()
				digest := strings.TrimSpace(string(output))
				if expectedError != "" {
					if err == nil || len(output) != 0 || !strings.Contains(diagnostics.String(), expectedError) {
						test.Errorf("%s: expected failure %q, got %v, output=%s, stderr=%s", mode, expectedError, err, output, diagnostics.String())
					}
				} else if err != nil || !validDigest.MatchString(digest) || (mode == "load" && digest != reference) {
					test.Fatalf("%s: expected verified digest, got %v, output=%s, stderr=%s", mode, err, output, diagnostics.String())
				}
				return digest
			}
			switch failure {
			case "checksum":
				writeFixtureFile(test, root, "images/pivotflow-image-arm64.tar", []byte("damaged"))
			case "wrong-file":
				writeFixtureFile(test, root, "images/pivotflow-image-arm64.tar.sha256", []byte(releaseassets.Hash([]byte("arm64"))+"  pivotflow-image-amd64.tar\n"))
			case "missing", "missing-native":
				file := "images/image-assets-arm64.json"
				if failure == "missing-native" {
					file = "dist/pivotflow-linux-arm64.assets.json"
				}
				if err := os.Remove(filepath.Join(root, file)); err != nil {
					test.Fatal(err)
				}
			case "proof":
				writeFixtureFile(test, root, "images/image-assets-arm64.json", []byte("another release"))
			case "bad-id":
				writeFixtureFile(test, root, "images/pivotflow-image-arm64.id", []byte("sha256:broken\n"))
			}
			digest := runStep("verify", "dist", scenario.verifyError)
			if scenario.verifyError == "" {
				switch failure {
				case "replacement":
					archive("arm64", "different image and checksum")
				case "changed-id":
					writeFixtureFile(test, root, "images/pivotflow-image-arm64.id", []byte("sha256:"+strings.Repeat("0", 64)+"\n"))
				case "changed-proof":
					writeFixtureFile(test, root, "images/image-assets-amd64.json", []byte("another proof"))
				case "wrong-digest":
					digest = strings.Repeat("0", 64)
				case "bad-digest":
					digest = strings.Repeat("z", 64)
				case "empty-digest":
					digest = ""
				}
				runStep("load", digest, scenario.loadError)
			}
			log, err := os.ReadFile(filepath.Join(root, "docker.log"))
			if err != nil && !os.IsNotExist(err) {
				test.Fatal(err)
			}
			if string(log) != scenario.calls {
				test.Fatalf("expected Docker calls %q, got %q", scenario.calls, log)
			}
		})
	}
}
