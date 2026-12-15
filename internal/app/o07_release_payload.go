package app

import (
	"github.com/yzgolden86/PivotFlow/internal/version"
)

type upgradeReadinessView struct {
	Ready   bool              `json:"ready"`
	Status  string            `json:"status"`
	Reasons []string          `json:"reasons"`
	Checks  map[string]string `json:"checks"`
}

func (s *Server) versionReleaseChannel() version.ReleaseChannel {
	if s != nil && s.updateManager != nil {
		return s.updateManager.ReleaseChannel()
	}
	if s == nil || s.configService == nil {
		return version.ReleaseChannelStable
	}
	return s.configuredReleaseChannel()
}

func releaseInspectionForVersion(tag string, channel version.ReleaseChannel) version.ReleaseInspectionResult {
	return version.ReleaseInspection(tag, channel, version.ReleaseArtifact{})
}

func upgradeReadinessForRelease(tag string, channel version.ReleaseChannel) upgradeReadinessView {
	release := releaseInspectionForVersion(tag, channel).Release
	checks := map[string]string{
		"artifact_identity":     "unverified",
		"signature_identity":    "unverified",
		"schema_compatibility":  "unknown",
		"backup_generation":     "unknown",
		"post_backup_changes":   "unknown",
		"credential_rotation":   "unknown",
		"automatic_application": "disabled",
	}
	reasons := []string{
		"检查更新只读取发布信息，不会下载、替换、迁移或重启。",
		"制品只显示发布页信息；checksum 与签名身份需在升级演练中另行核验。",
		"数据库兼容性、备份代际、升级后新调用和凭证轮换需按升级文档逐项确认。",
	}
	if channel == version.ReleaseChannelStable && !release.Stable {
		reasons = append([]string{"未分类版本或预发布版本不满足稳定版偏好。"}, reasons...)
		checks["release_class"] = "blocked"
	}
	if checks["release_class"] == "" {
		checks["release_class"] = "accepted"
	}
	return upgradeReadinessView{Ready: false, Status: "blocked", Reasons: reasons, Checks: checks}
}

func versionPayload(currentVersion string, state version.UpdateState, channel version.ReleaseChannel) map[string]any {
	targetTag := state.LatestVersion
	if targetTag == "" {
		targetTag = currentVersion
	}
	classified := releaseInspectionForVersion(targetTag, channel)
	payload := map[string]any{
		"version":           currentVersion,
		"has_update":        state.HasUpdate && state.LastError == "",
		"latest_version":    state.LatestVersion,
		"release_url":       state.ReleaseURL,
		"last_check":        state.LastCheck,
		"last_error":        state.LastError,
		"release_class":     classified.Release,
		"artifact":          classified.Artifact,
		"upgrade_readiness": upgradeReadinessForRelease(targetTag, channel),
	}
	if state.LastError != "" {
		payload["error"] = state.LastError
		payload["message"] = "上游版本检查失败"
	}
	return payload
}
