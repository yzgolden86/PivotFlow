package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

var ErrModelCatalogOverrideConflict = errors.New("model catalog override revision conflict")
var ErrModelCatalogOverrideDocumentInvalid = errors.New("model catalog override document invalid")

const modelCatalogOverrideDocumentMaxBytes = 1 << 20

type settingCAS interface {
	CompareAndSwapSetting(context.Context, string, string, string) (bool, error)
}

type modelCatalogSettingReader interface {
	GetSetting(context.Context, string) (*model.SystemSetting, error)
}

// ReadModelCatalogOverride reads the authoritative settings document; hybrid
// replicas never determine the revision used by an editor.
func ReadModelCatalogOverride(ctx context.Context, store Store, modelName string) (*model.CatalogOverrideRecord, error) {
	if err := (model.CatalogOverrideRecord{Model: modelName}).Validate(); err != nil {
		return nil, err
	}
	records, err := ReadModelCatalogOverrides(ctx, store)
	if err != nil {
		return nil, err
	}
	if record, exists := records[modelName]; exists {
		cloned := record.Clone()
		return &cloned, nil
	}
	return &model.CatalogOverrideRecord{Model: modelName, Fields: model.CatalogOverrideFields{}, History: []model.CatalogOverrideHistory{}}, nil
}

func ReadModelCatalogOverrides(ctx context.Context, store Store) (map[string]model.CatalogOverrideRecord, error) {
	source := ConfigurationSource(store)
	reader, ok := source.(modelCatalogSettingReader)
	if !ok || source == nil {
		return nil, errors.New("model catalog override authoritative reader unavailable")
	}
	setting, err := reader.GetSetting(ctx, model.ModelCatalogOverridesSettingKey)
	if err != nil {
		return nil, fmt.Errorf("read model catalog overrides: %w", err)
	}
	document, err := decodeModelCatalogOverrideDocument(setting.Value)
	if err != nil {
		return nil, err
	}
	for name, record := range document.Records {
		document.Records[name] = record.Clone()
	}
	return document.Records, nil
}

// SaveModelCatalogOverride persists one exact-name override using a root
// document CAS. A concurrent update to another model is reread and merged;
// a stale revision for the same model returns a conflict.
func SaveModelCatalogOverride(ctx context.Context, store Store, proposed model.CatalogOverrideRecord, expectedRevision uint64) (*model.CatalogOverrideRecord, error) {
	if err := proposed.Validate(); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, errors.New("model catalog override store unavailable")
	}
	reader, ok := ConfigurationSource(store).(modelCatalogSettingReader)
	if !ok {
		return nil, errors.New("model catalog override authoritative reader unavailable")
	}
	cas, ok := store.(settingCAS)
	if !ok {
		cas, ok = ConfigurationSource(store).(settingCAS)
	}
	if !ok {
		return nil, errors.New("model catalog override conditional writer unavailable")
	}
	for attempt := 0; attempt < 3; attempt++ {
		setting, err := reader.GetSetting(ctx, model.ModelCatalogOverridesSettingKey)
		if err != nil {
			return nil, fmt.Errorf("read model catalog overrides: %w", err)
		}
		document, err := decodeModelCatalogOverrideDocument(setting.Value)
		if err != nil {
			return nil, err
		}
		current, exists := document.Records[proposed.Model]
		currentRevision := uint64(0)
		if exists {
			currentRevision = current.Revision
		}
		if currentRevision != expectedRevision {
			return nil, ErrModelCatalogOverrideConflict
		}
		if currentRevision >= uint64(1<<53-1) {
			return nil, fmt.Errorf("model catalog override revision limit reached")
		}
		if !exists && len(document.Records) >= model.CatalogOverrideMaxRecords {
			return nil, fmt.Errorf("model catalog override limit reached")
		}
		now := time.Now().UTC()
		next := proposed.Clone()
		next.Revision = currentRevision + 1
		next.UpdatedAt = now
		next.History = append([]model.CatalogOverrideHistory(nil), current.History...)
		if currentRevision > 0 {
			next.History = append(next.History, model.CatalogOverrideHistory{Revision: current.Revision, UpdatedAt: current.UpdatedAt, Note: current.Note, Previous: cloneOverrideFields(current.Fields)})
		}
		if len(next.History) > model.CatalogOverrideMaxHistory {
			next.History = append([]model.CatalogOverrideHistory(nil), next.History[len(next.History)-model.CatalogOverrideMaxHistory:]...)
		}
		if next.History == nil {
			next.History = []model.CatalogOverrideHistory{}
		}
		document.Records[proposed.Model] = next
		encoded, err := json.Marshal(document)
		if err != nil {
			return nil, fmt.Errorf("encode model catalog overrides: %w", err)
		}
		if len(encoded) > modelCatalogOverrideDocumentMaxBytes {
			return nil, fmt.Errorf("model catalog override document exceeds size limit")
		}
		updated, err := cas.CompareAndSwapSetting(ctx, model.ModelCatalogOverridesSettingKey, setting.Value, string(encoded))
		if err != nil {
			if updated {
				result := next.Clone()
				if _, hybrid := store.(*HybridStore); hybrid {
					return &result, &ConfigurationCacheDegradedError{Err: err}
				}
				return &result, err
			}
			return nil, err
		}
		if updated {
			result := next.Clone()
			return &result, nil
		}
	}
	return nil, ErrModelCatalogOverrideConflict
}

func decodeModelCatalogOverrideDocument(value string) (*model.CatalogOverrideDocument, error) {
	if len(value) == 0 || len(value) > modelCatalogOverrideDocumentMaxBytes {
		return nil, fmt.Errorf("%w: invalid document size", ErrModelCatalogOverrideDocumentInvalid)
	}
	if err := rejectDuplicateJSONKeys([]byte(value)); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrModelCatalogOverrideDocumentInvalid, err)
	}
	decoder := json.NewDecoder(strings.NewReader(value))
	decoder.DisallowUnknownFields()
	var document model.CatalogOverrideDocument
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrModelCatalogOverrideDocumentInvalid, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrModelCatalogOverrideDocumentInvalid, err)
	}
	if document.Version != model.CatalogOverrideDocumentVersion || document.Records == nil || len(document.Records) > model.CatalogOverrideMaxRecords {
		return nil, fmt.Errorf("%w: unsupported version or record count", ErrModelCatalogOverrideDocumentInvalid)
	}
	for name, record := range document.Records {
		if record.Model != name || record.Revision == 0 || record.Revision > uint64(1<<53-1) || len(record.History) > model.CatalogOverrideMaxHistory {
			return nil, fmt.Errorf("%w: invalid record identity or revision", ErrModelCatalogOverrideDocumentInvalid)
		}
		if err := record.Validate(); err != nil {
			return nil, fmt.Errorf("%w: invalid record: %v", ErrModelCatalogOverrideDocumentInvalid, err)
		}
		previousRevision := uint64(0)
		for _, item := range record.History {
			if item.Revision <= previousRevision || item.Revision >= record.Revision || item.UpdatedAt.IsZero() || item.Validate() != nil {
				return nil, fmt.Errorf("%w: invalid history", ErrModelCatalogOverrideDocumentInvalid)
			}
			previousRevision = item.Revision
		}
	}
	return &document, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected trailing JSON")
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, isDelimiter := token.(json.Delim)
	if !isDelimiter {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]bool)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok || seen[key] {
				return errors.New("invalid or duplicate object key")
			}
			seen[key] = true
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	case '[':
		for decoder.More() {
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	default:
		return errors.New("unexpected JSON delimiter")
	}
}

func cloneOverrideFields(fields model.CatalogOverrideFields) model.CatalogOverrideFields {
	return (model.CatalogOverrideRecord{Fields: fields}).Clone().Fields
}
