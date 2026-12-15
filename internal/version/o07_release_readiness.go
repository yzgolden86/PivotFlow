package version

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"golang.org/x/mod/semver"
)

var (
	errPrereleaseOnStableChannel = errors.New("prerelease cannot satisfy the stable channel")
	errSchemaIncompatible        = errors.New("target schema compatibility is not verified")
	errBackupGenerationMissing   = errors.New("upgrade requires a named backup generation")
	errBackupGenerationWritable  = errors.New("backup generation must be treated as read-only before upgrade")
	errUpgradeAfterNewCalls      = errors.New("new calls since backup require an explicit forward fix or manual reconciliation")
	errUpgradeAfterKeyRotation   = errors.New("credential rotation since backup requires reauthentication or an explicit forward fix")
)

var stableReleaseTagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+$`)

// ReleaseClass distinguishes published version families without treating a
// prerelease, branch build, or main tag as a stable release.
type ReleaseClass struct {
	Channel ReleaseChannel `json:"channel"`
	Kind    string         `json:"kind"`
	Stable  bool           `json:"stable"`
}

// classifyRelease applies the selected channel policy to a concrete tag.
func classifyRelease(tag string, channel ReleaseChannel) ReleaseClass {
	if channel == "" {
		channel = ReleaseChannelStable
	}
	class := ReleaseClass{Channel: channel, Kind: "unclassified"}
	normalized := strings.TrimSpace(tag)
	stableTag := stableReleaseTagPattern.MatchString(normalized) && semver.IsValid(normalized)
	switch {
	case stableTag && channel == ReleaseChannelStable:
		class.Kind, class.Stable = "stable", true
	case stableTag && channel == ReleaseChannelPreview:
		class.Kind, class.Stable = "stable", true
	case channel == ReleaseChannelPreview && semver.IsValid(normalized) && semver.Prerelease(normalized) != "":
		class.Kind = "pre_release"
	case channel == ReleaseChannelPreview:
		class.Kind = "unclassified"
	default:
		class.Kind = "unclassified"
	}
	return class
}

// ReleaseArtifact identifies one published binary. Verified means checksum
// verification only; it never implies signature or signer verification.
type ReleaseArtifact struct {
	Name       string `json:"name"`
	SHA256     string `json:"sha256"`
	Verified   bool   `json:"verified"`
	SourceName string `json:"source_name"`
}

// ArtifactIdentity is the read-only projection exposed to the console.
type ArtifactIdentity struct {
	Name              string `json:"name"`
	SHA256            string `json:"sha256"`
	Verified          bool   `json:"verified"`
	SourceName        string `json:"source_name"`
	SignatureVerified bool   `json:"signature_verified"`
	SignerIdentity    string `json:"signer_identity"`
}

func NewArtifactIdentity(artifact ReleaseArtifact) ArtifactIdentity {
	return ArtifactIdentity{
		Name: artifact.Name, SHA256: artifact.SHA256, Verified: artifact.Verified, SourceName: artifact.SourceName,
	}
}

func (identity ArtifactIdentity) Validate(expectedPlatform ...string) error {
	if strings.TrimSpace(identity.Name) == "" {
		return errors.New("artifact name is required")
	}
	platform := strings.Split(strings.TrimPrefix(identity.Name, "pivotflow-"), "-")
	if len(platform) != 2 {
		return errors.New("unsupported artifact name")
	}
	expectedName, supported := releaseAssetName(platform[0], platform[1])
	if !supported || identity.Name != expectedName {
		return errors.New("unsupported artifact name or platform")
	}
	if len(expectedPlatform) != 0 {
		if len(expectedPlatform) != 2 {
			return errors.New("expected artifact platform requires GOOS and GOARCH")
		}
		expectedName, supported = releaseAssetName(expectedPlatform[0], expectedPlatform[1])
		if !supported || identity.Name != expectedName {
			return errors.New("artifact does not match expected target platform")
		}
	}
	if len(identity.SHA256) != sha256.Size*2 {
		return errors.New("artifact SHA256 must contain 64 hexadecimal characters")
	}
	if _, err := hex.DecodeString(identity.SHA256); err != nil {
		return errors.New("artifact SHA256 must contain 64 hexadecimal characters")
	}
	if strings.TrimSpace(identity.SourceName) == "" {
		return errors.New("artifact source is required")
	}
	if !identity.Verified {
		return errors.New("artifact checksum is not verified")
	}
	return nil
}

// UpgradeReadiness is a pre-upgate checklist. It does not download, replace,
// migrate, or restart anything.
type UpgradeReadiness struct {
	CurrentVersion      string           `json:"current_version"`
	TargetVersion       string           `json:"target_version"`
	Channel             ReleaseChannel   `json:"channel"`
	ReleaseClass        ReleaseClass     `json:"release_class"`
	Artifact            ArtifactIdentity `json:"artifact"`
	GOOS                string           `json:"goos"`
	GOARCH              string           `json:"goarch"`
	SchemaCompatible    bool             `json:"schema_compatible"`
	BackupGeneration    string           `json:"backup_generation"`
	BackupReadOnly      bool             `json:"backup_read_only"`
	NewCallsSinceBackup int              `json:"new_calls_since_backup"`
	CredentialsRotated  bool             `json:"credentials_rotated"`
}

func (r UpgradeReadiness) Validate() error {
	if strings.TrimSpace(r.TargetVersion) == "" {
		return errors.New("target version is required")
	}
	channel, err := ParseReleaseChannel(string(r.Channel))
	if err != nil {
		return err
	}
	class := classifyRelease(r.TargetVersion, channel)
	if r.ReleaseClass != class {
		return fmt.Errorf("release classification does not match target %s and channel %s", r.TargetVersion, channel)
	}
	if channel == ReleaseChannelStable && !class.Stable {
		return errPrereleaseOnStableChannel
	}
	if class.Kind == "unclassified" {
		return errors.New("target release is unclassified")
	}
	if err := r.Artifact.Validate(r.GOOS, r.GOARCH); err != nil {
		return err
	}
	if !r.SchemaCompatible {
		return errSchemaIncompatible
	}
	if strings.TrimSpace(r.BackupGeneration) == "" {
		return errBackupGenerationMissing
	}
	if !r.BackupReadOnly {
		return errBackupGenerationWritable
	}
	if r.NewCallsSinceBackup > 0 {
		return errUpgradeAfterNewCalls
	}
	if r.CredentialsRotated {
		return errUpgradeAfterKeyRotation
	}
	return nil
}

// ReleaseInspection combines the release class with the checksum identity that
// is actually available to this build.
func ReleaseInspection(tag string, channel ReleaseChannel, artifact ReleaseArtifact) ReleaseInspectionResult {
	return ReleaseInspectionResult{Release: classifyRelease(tag, channel), Artifact: NewArtifactIdentity(artifact)}
}

type ReleaseInspectionResult struct {
	Release  ReleaseClass     `json:"release"`
	Artifact ArtifactIdentity `json:"artifact"`
}
