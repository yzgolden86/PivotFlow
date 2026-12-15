package app

import (
	"net/http"
	"reflect"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/model"

	"github.com/gin-gonic/gin"
)

type channelKeyEditorPlan struct {
	strategy        string
	keyChanged      bool
	strategyChanged bool
	noteChanged     bool
	metadataChanged bool
	notesByIndex    map[int]string
	metadataByIndex map[int]model.APIKey
}

func planChannelKeyEditorChanges(oldKeys []*model.APIKey, newKeys []ChannelAPIKeyRequest, requestedStrategy string) channelKeyEditorPlan {
	plan := channelKeyEditorPlan{
		strategy:        strings.TrimSpace(requestedStrategy),
		notesByIndex:    make(map[int]string),
		metadataByIndex: make(map[int]model.APIKey),
	}
	if plan.strategy == "" {
		plan.strategy = model.KeyStrategySequential
	}

	plan.keyChanged = len(oldKeys) != len(newKeys)
	if !plan.keyChanged {
		for index, oldKey := range oldKeys {
			if oldKey == nil || oldKey.APIKey != newKeys[index].APIKey {
				plan.keyChanged = true
				break
			}
		}
	}
	if plan.keyChanged {
		return plan
	}

	for index, oldKey := range oldKeys {
		if oldKey == nil {
			continue
		}
		newKey := newKeys[index]
		if oldKey.Note != newKey.Note {
			plan.notesByIndex[oldKey.KeyIndex] = newKey.Note
		}
		metadataProvided := newKey.AllowedModels != nil || newKey.ModelScopeEmpty != nil || newKey.CostMultiplier != nil
		if !metadataProvided {
			continue
		}
		metadata := *oldKey
		if newKey.AllowedModels != nil {
			metadata.AllowedModels = newKey.AllowedModels
		}
		if newKey.ModelScopeEmpty != nil {
			metadata.ModelScopeEmpty = *newKey.ModelScopeEmpty
		}
		if newKey.CostMultiplier != nil {
			metadata.CostMultiplier = *newKey.CostMultiplier
		}
		if !apiKeyModelsEqual(oldKey.AllowedModels, metadata.AllowedModels) ||
			oldKey.ModelScopeEmpty != metadata.ModelScopeEmpty ||
			oldKey.CostMultiplier != metadata.CostMultiplier {
			plan.metadataByIndex[oldKey.KeyIndex] = metadata
		}
	}
	plan.noteChanged = len(plan.notesByIndex) > 0
	plan.metadataChanged = len(plan.metadataByIndex) > 0
	if len(oldKeys) > 0 && len(newKeys) > 0 {
		oldStrategy := channelKeyStrategy(oldKeys)
		plan.strategyChanged = oldStrategy != plan.strategy
	}
	return plan
}

func (p channelKeyEditorPlan) changesKeys() bool {
	return p.keyChanged || p.strategyChanged || p.noteChanged || p.metadataChanged
}

func channelEditorChangedFieldCategories(existing, next *model.Config, keyPlan channelKeyEditorPlan) []string {
	if existing == nil || next == nil {
		return nil
	}
	fields := make([]string, 0, 8)
	appendField := func(changed bool, name string) {
		if changed {
			fields = append(fields, name)
		}
	}
	appendField(existing.Name != next.Name, "name")
	appendField(!channelURLsEqual(existing.URLs, next.URLs), "urls")
	appendField(existing.GetAuthType() != next.GetAuthType(), "auth_type")
	appendField(existing.Priority != next.Priority || existing.RPMLimit != next.RPMLimit || existing.MaxConcurrency != next.MaxConcurrency, "routing")
	appendField(!modelEntriesEqual(existing.ModelEntries, next.ModelEntries), "models")
	appendField(existing.DailyCostLimit != next.DailyCostLimit || existing.CostMultiplier != next.CostMultiplier, "cost")
	appendField(keyPlan.changesKeys(), "keys")
	appendField(channelPolicyChanged(existing, next), "policy")
	return fields
}

func channelURLsEqual(left, right model.ChannelURLs) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index].URL != right[index].URL || left[index].Exact != right[index].Exact || !slicesEqual(left[index].Protocols, right[index].Protocols) {
			return false
		}
	}
	return true
}

func slicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func channelPolicyChanged(left, right *model.Config) bool {
	return left.Enabled != right.Enabled ||
		left.Websockets != right.Websockets ||
		left.GetProtocolTransformMode() != right.GetProtocolTransformMode() ||
		left.ScheduledCheckEnabled != right.ScheduledCheckEnabled ||
		left.ScheduledCheckModel != right.ScheduledCheckModel ||
		left.ProxyURL != right.ProxyURL ||
		left.AvailableTimeStart != right.AvailableTimeStart ||
		left.AvailableTimeEnd != right.AvailableTimeEnd ||
		left.RetryOtherKeysOnFailure != right.RetryOtherKeysOnFailure ||
		!reflect.DeepEqual(left.CustomRequestRules, right.CustomRequestRules) ||
		!reflect.DeepEqual(left.CooldownDetectionRules, right.CooldownDetectionRules)
}

type channelConfigConflictData struct {
	CurrentRevision  uint64         `json:"current_revision"`
	CurrentUpdatedAt model.JSONTime `json:"current_updated_at"`
	ChangedFields    []string       `json:"changed_fields"`
}

func (s *Server) respondChannelConfigConflict(c *gin.Context, channelID int64, changedFields []string) {
	current, err := s.store.GetConfig(c.Request.Context(), channelID)
	if err != nil {
		RespondErrorMsg(c, http.StatusConflict, "渠道配置已在其他窗口更新；当前草稿未保存，请重新核对最新版本")
		return
	}
	if changedFields == nil {
		changedFields = []string{}
	}
	RespondErrorWithData(c, http.StatusConflict, "渠道配置已在其他窗口更新；当前草稿未保存，请重新核对最新版本", channelConfigConflictData{
		CurrentRevision:  current.Revision,
		CurrentUpdatedAt: current.UpdatedAt,
		ChangedFields:    changedFields,
	})
}
