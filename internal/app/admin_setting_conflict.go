package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"

	"github.com/gin-gonic/gin"
)

type settingRevisionConflictError struct {
	keys             []string
	currentRevisions map[string]string
}

func (e *settingRevisionConflictError) Error() string {
	return "settings revision conflict"
}

type settingRevisionConflictData struct {
	ChangedKeys      []string          `json:"changed_keys"`
	CurrentRevisions map[string]string `json:"current_revisions"`
}

type batchSettingUpdateEnvelope struct {
	Values            map[string]string `json:"values"`
	ExpectedRevisions map[string]string `json:"expected_revisions"`
}

func settingRevision(key, value string) string {
	sum := sha256.Sum256([]byte(key + "\x00" + value))
	return hex.EncodeToString(sum[:])
}

func newSettingRevisionConflict(current map[string]string) error {
	keys := make([]string, 0, len(current))
	for key := range current {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return &settingRevisionConflictError{keys: keys, currentRevisions: current}
}

func respondSettingRevisionConflict(c *gin.Context, err error) bool {
	var conflict *settingRevisionConflictError
	if !errors.As(err, &conflict) {
		return false
	}
	current := conflict.currentRevisions
	if current == nil {
		current = map[string]string{}
	}
	RespondErrorWithData(c, http.StatusConflict, "设置已在其他窗口更新；当前草稿未保存，请重新核对最新版本", settingRevisionConflictData{
		ChangedKeys:      append([]string(nil), conflict.keys...),
		CurrentRevisions: current,
	})
	return true
}

func (s *Server) updateSettingWithRevision(ctx context.Context, key, value, expectedRevision string) error {
	err := storage.WithConfigurationTransaction(ctx, s.store, func(txCtx context.Context, tx storage.Store) error {
		current, err := tx.GetSetting(txCtx, key)
		if err != nil {
			return err
		}
		currentRevision := settingRevision(current.Key, current.Value)
		if currentRevision != expectedRevision {
			return newSettingRevisionConflict(map[string]string{key: currentRevision})
		}
		updated, err := tx.CompareAndSwapSetting(txCtx, key, current.Value, value)
		if err != nil {
			return err
		}
		if !updated {
			latest, readErr := tx.GetSetting(txCtx, key)
			if readErr != nil {
				return readErr
			}
			return newSettingRevisionConflict(map[string]string{key: settingRevision(latest.Key, latest.Value)})
		}
		return nil
	})
	if storage.IsConfigurationCacheDegraded(err) {
		return nil
	}
	return err
}

func (s *Server) batchUpdateSettingsWithRevisions(
	ctx context.Context,
	values map[string]string,
	expected map[string]string,
) (map[string]string, error) {
	revisions := make(map[string]string, len(values))
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	err := storage.WithConfigurationTransaction(ctx, s.store, func(txCtx context.Context, tx storage.Store) error {
		currentValues := make(map[string]*model.SystemSetting, len(expected))
		conflicts := make(map[string]string)
		for _, key := range keys {
			expectedRevision := strings.TrimSpace(expected[key])
			if expectedRevision == "" {
				continue
			}
			current, err := tx.GetSetting(txCtx, key)
			if err != nil {
				return err
			}
			currentRevision := settingRevision(current.Key, current.Value)
			if currentRevision != expectedRevision {
				conflicts[key] = currentRevision
				continue
			}
			currentValues[key] = current
		}
		if len(conflicts) > 0 {
			return newSettingRevisionConflict(conflicts)
		}

		for _, key := range keys {
			expectedRevision := strings.TrimSpace(expected[key])
			if expectedRevision == "" {
				if err := tx.UpdateSetting(txCtx, key, values[key]); err != nil {
					return err
				}
				revisions[key] = settingRevision(key, values[key])
				continue
			}
			current := currentValues[key]
			updated, err := tx.CompareAndSwapSetting(txCtx, key, current.Value, values[key])
			if err != nil {
				return err
			}
			if !updated {
				latest, readErr := tx.GetSetting(txCtx, key)
				if readErr != nil {
					return readErr
				}
				return newSettingRevisionConflict(map[string]string{key: settingRevision(latest.Key, latest.Value)})
			}
			revisions[key] = settingRevision(key, values[key])
		}
		return nil
	})
	if err != nil && !storage.IsConfigurationCacheDegraded(err) {
		return nil, err
	}
	return revisions, nil
}

func decodeSettingBatchRequest(raw []byte) (map[string]string, map[string]string, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, nil, err
	}
	if valuesRaw, ok := object["values"]; ok {
		var envelope batchSettingUpdateEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return nil, nil, err
		}
		var values map[string]string
		if len(valuesRaw) > 0 {
			if err := json.Unmarshal(valuesRaw, &values); err != nil {
				return nil, nil, fmt.Errorf("values must be a setting map: %w", err)
			}
		}
		if envelope.ExpectedRevisions == nil {
			envelope.ExpectedRevisions = map[string]string{}
		}
		return values, envelope.ExpectedRevisions, nil
	}
	var legacy map[string]string
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, nil, err
	}
	return legacy, map[string]string{}, nil
}
