package releaseassets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
)

const ManifestName = "release-assets.json"

type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	SourceCommit  string `json:"source_commit"`
	SourceFiles   []File `json:"source_files"`
	Files         []File `json:"files"`
}

type Identity struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	GOOS    string `json:"goos"`
	GOARCH  string `json:"goarch"`
}

type Report struct {
	Identity       Identity `json:"identity"`
	Manifest       Manifest `json:"manifest"`
	ManifestSHA256 string   `json:"manifest_sha256"`
	BinarySHA256   string   `json:"binary_sha256"`
}

func Create(web, source fs.FS, commit string) (Manifest, error) {
	manifest := Manifest{SchemaVersion: 1, SourceCommit: commit}
	var err error
	manifest.Files, err = scan(web, false)
	if err != nil {
		return manifest, err
	}
	manifest.SourceFiles, err = scan(source, true)
	if err != nil {
		return manifest, err
	}
	return manifest, Validate(manifest)
}

func Verify(web fs.FS, manifest Manifest) error {
	if err := Validate(manifest); err != nil {
		return err
	}
	actual, err := scan(web, false)
	if err != nil {
		return err
	}
	if !slices.Equal(actual, manifest.Files) {
		return errors.New("embedded web files differ from the validated release manifest")
	}
	return nil
}

func VerifySource(source fs.FS, manifest Manifest) error {
	if err := Validate(manifest); err != nil {
		return err
	}
	actual, err := scan(source, true)
	if err != nil {
		return err
	}
	if !slices.Equal(actual, manifest.SourceFiles) {
		return errors.New("console build inputs differ from the validated release manifest")
	}
	return nil
}

func Inspect(web fs.FS, identity Identity) (Report, error) {
	manifest, err := ReadManifest(web)
	if err != nil {
		return Report{}, err
	}
	if err := Verify(web, manifest); err != nil {
		return Report{}, err
	}
	if identity.Commit != manifest.SourceCommit || strings.TrimSpace(identity.Version) == "" ||
		strings.TrimSpace(identity.GOOS) == "" || strings.TrimSpace(identity.GOARCH) == "" {
		return Report{}, errors.New("actual binary identity is missing or does not match the release commit")
	}
	digest, err := Digest(manifest)
	if err != nil {
		return Report{}, err
	}
	return Report{Identity: identity, Manifest: manifest, ManifestSHA256: digest}, nil
}

func ReadManifest(web fs.FS) (Manifest, error) {
	var manifest Manifest
	payload, err := fs.ReadFile(web, ManifestName)
	if err != nil {
		return manifest, fmt.Errorf("read release manifest: %w", err)
	}
	if err := Decode(payload, &manifest); err != nil {
		return manifest, fmt.Errorf("decode release manifest: %w", err)
	}
	return manifest, Validate(manifest)
}

func Decode(payload []byte, destination any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("release evidence contains trailing data")
	}
	return nil
}

func Digest(manifest Manifest) (string, error) {
	if err := Validate(manifest); err != nil {
		return "", err
	}
	payload, err := json.Marshal(manifest)
	if err != nil {
		return "", err
	}
	return Hash(payload), nil
}

func Hash(payload []byte) string {
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func BinaryDigest(name string) (string, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", fmt.Errorf("release binary is not a non-empty regular file: %s", name)
	}
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func Validate(manifest Manifest) error {
	if manifest.SchemaVersion != 1 || (len(manifest.SourceCommit) != 40 && len(manifest.SourceCommit) != 64) || !validHex(manifest.SourceCommit) {
		return errors.New("release manifest requires schema 1 and a full hexadecimal source commit")
	}
	if err := validateFiles(manifest.Files, false); err != nil {
		return err
	}
	if err := validateFiles(manifest.SourceFiles, true); err != nil {
		return err
	}
	for _, required := range []string{"package.json", "package-lock.json", "index.html"} {
		if !hasFile(manifest.SourceFiles, required) {
			return fmt.Errorf("console build input is missing %s", required)
		}
	}
	if !hasFile(manifest.Files, "console/index.html") {
		return errors.New("release assets are missing the console entrypoint")
	}
	if !slices.ContainsFunc(manifest.SourceFiles, func(file File) bool { return strings.HasPrefix(file.Path, "src/") }) {
		return errors.New("console source input set is empty")
	}
	return nil
}

func validateFiles(files []File, source bool) error {
	if len(files) == 0 {
		return errors.New("release file list is empty")
	}
	seen := make(map[string]bool, len(files))
	previous := ""
	for _, file := range files {
		folded := strings.ToLower(file.Path)
		if !fs.ValidPath(file.Path) || file.Path == "." || strings.ContainsAny(file.Path, "\\:\x00\r\n") ||
			file.Path == ManifestName || seen[folded] || file.Path <= previous || file.Size < 0 ||
			len(file.SHA256) != 64 || !validHex(file.SHA256) {
			return fmt.Errorf("invalid, unsorted or duplicate release file: %q", file.Path)
		}
		if source && !sourceInput(file.Path) {
			return fmt.Errorf("unexpected console build input: %q", file.Path)
		}
		seen[folded] = true
		previous = file.Path
	}
	return nil
}

func hasFile(files []File, name string) bool {
	return slices.ContainsFunc(files, func(file File) bool { return file.Path == name && file.Size > 0 })
}

func validHex(value string) bool {
	_, err := hex.DecodeString(value)
	return err == nil && value == strings.ToLower(value)
}

func sourceInput(name string) bool {
	if strings.HasPrefix(name, "src/") || strings.HasPrefix(name, "public/") {
		return true
	}
	if strings.Contains(name, "/") {
		return false
	}
	return name == "package.json" || name == "package-lock.json" || name == "index.html" ||
		strings.HasPrefix(name, "vite.config.") || (strings.HasPrefix(name, "tsconfig") && strings.HasSuffix(name, ".json"))
}

func scan(filesystem fs.FS, source bool) ([]File, error) {
	if filesystem == nil {
		return nil, errors.New("release filesystem is unavailable")
	}
	files := make([]File, 0)
	err := fs.WalkDir(filesystem, ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if source && name != "." && name != "src" && name != "public" && !sourceInput(name) {
				return fs.SkipDir
			}
			return nil
		}
		if source && (name == "src" || name == "public") {
			return fmt.Errorf("console build input root is not a directory: %s", name)
		}
		if source && !sourceInput(name) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("release input is not a regular file: %s", name)
		}
		if name == ManifestName {
			return nil
		}
		payload, err := fs.ReadFile(filesystem, name)
		if err != nil {
			return err
		}
		files = append(files, File{Path: name, Size: int64(len(payload)), SHA256: Hash(payload)})
		return nil
	})
	slices.SortFunc(files, func(left, right File) int { return strings.Compare(left.Path, right.Path) })
	return files, err
}
