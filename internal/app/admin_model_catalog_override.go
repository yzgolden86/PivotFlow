package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/storage"
)

const modelCatalogOverrideRequestMaxBytes = 32 << 10

type modelCatalogOverrideUpdateRequest struct {
	Model            string                       `json:"model"`
	ExpectedRevision *uint64                      `json:"expected_revision"`
	Fields           *model.CatalogOverrideFields `json:"fields"`
	Note             string                       `json:"note,omitempty"`
}

type modelCatalogOverrideAPIRecord struct {
	Version int `json:"version"`
	model.CatalogOverrideRecord
}

type modelCatalogOverrideSaveResponse struct {
	Record          modelCatalogOverrideAPIRecord `json:"record"`
	ReplicaDegraded bool                          `json:"replica_degraded"`
}

func (s *Server) HandleGetModelCatalogOverride(c *gin.Context) {
	query := c.Request.URL.Query()
	if len(query) != 1 || len(query["model"]) != 1 || strings.TrimSpace(query.Get("model")) == "" {
		RespondErrorMsg(c, http.StatusBadRequest, "exact model query is required")
		return
	}
	modelName := query.Get("model")
	if err := (model.CatalogOverrideRecord{Model: modelName}).Validate(); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid exact model")
		return
	}
	record, err := storage.ReadModelCatalogOverride(c.Request.Context(), s.store, modelName)
	if err != nil {
		RespondErrorMsg(c, http.StatusInternalServerError, "model_catalog_override_unavailable")
		return
	}
	c.Header("Cache-Control", "no-store")
	RespondJSON(c, http.StatusOK, modelCatalogOverrideAPIRecord{Version: model.CatalogOverrideDocumentVersion, CatalogOverrideRecord: *record})
}

func (s *Server) HandleUpdateModelCatalogOverride(c *gin.Context) {
	requestBody, err := io.ReadAll(io.LimitReader(c.Request.Body, modelCatalogOverrideRequestMaxBytes+1))
	if err != nil || len(requestBody) == 0 || len(requestBody) > modelCatalogOverrideRequestMaxBytes {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override request size")
		return
	}
	if err := rejectDuplicateJSONKeys(requestBody); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override JSON")
		return
	}
	if err := validateCatalogOverrideRequestShape(requestBody); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override JSON")
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(requestBody))
	decoder.DisallowUnknownFields()
	var request modelCatalogOverrideUpdateRequest
	if err := decoder.Decode(&request); err != nil || request.ExpectedRevision == nil || request.Fields == nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override request")
		return
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override JSON")
		return
	}
	if err := (model.CatalogOverrideRecord{Model: request.Model, Fields: *request.Fields, Note: request.Note}).Validate(); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override fields")
		return
	}
	if *request.ExpectedRevision > uint64(1<<53-1) {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model catalog override revision")
		return
	}
	record, err := storage.SaveModelCatalogOverride(c.Request.Context(), s.store,
		model.CatalogOverrideRecord{Model: request.Model, Fields: *request.Fields, Note: request.Note}, *request.ExpectedRevision)
	if errors.Is(err, storage.ErrModelCatalogOverrideConflict) {
		RespondErrorMsg(c, http.StatusConflict, "model catalog override changed; reload before saving")
		return
	}
	if err != nil && storage.IsConfigurationCacheDegraded(err) && record != nil {
		c.Header("Cache-Control", "no-store")
		RespondJSON(c, http.StatusOK, modelCatalogOverrideSaveResponse{Record: modelCatalogOverrideAPIRecord{Version: model.CatalogOverrideDocumentVersion, CatalogOverrideRecord: *record}, ReplicaDegraded: true})
		return
	}
	if err != nil {
		RespondErrorMsg(c, http.StatusServiceUnavailable, "model catalog override save outcome unavailable; reload before retrying")
		return
	}
	c.Header("Cache-Control", "no-store")
	RespondJSON(c, http.StatusOK, modelCatalogOverrideSaveResponse{Record: modelCatalogOverrideAPIRecord{Version: model.CatalogOverrideDocumentVersion, CatalogOverrideRecord: *record}})
}

func validateCatalogOverrideRequestShape(data []byte) error {
	var request map[string]json.RawMessage
	if err := json.Unmarshal(data, &request); err != nil {
		return err
	}
	if err := validateExactJSONKeys(request, "model", "expected_revision", "fields", "note"); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(request["fields"], &fields); err != nil || fields == nil {
		return fmt.Errorf("fields must be an object")
	}
	if err := validateExactJSONKeys(fields, "provider", "input_modalities", "output_modalities", "context_tokens", "max_output_tokens", "tools", "structured_output", "reasoning", "pricing"); err != nil {
		return err
	}
	for name, raw := range fields {
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return fmt.Errorf("%s must be omitted or contain a value", name)
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil || members == nil {
			return fmt.Errorf("%s must be an object", name)
		}
		if name == "pricing" {
			if err := validateExactJSONKeys(members, "status", "kind", "currency", "input_price", "output_price", "cache_read_price", "cache_write_price", "per_call_price", "tiers"); err != nil {
				return err
			}
			if tiers, exists := members["tiers"]; exists && !bytes.Equal(bytes.TrimSpace(tiers), []byte("null")) {
				var tierList []map[string]json.RawMessage
				if err := json.Unmarshal(tiers, &tierList); err != nil {
					return fmt.Errorf("pricing tiers must be an array")
				}
				for _, tier := range tierList {
					if err := validateExactJSONKeys(tier, "max_input_tokens", "input_price", "output_price", "cache_read_price"); err != nil {
						return err
					}
					if _, exists := tier["max_input_tokens"]; !exists {
						return fmt.Errorf("pricing tier boundary is required")
					}
					if _, exists := tier["input_price"]; !exists {
						return fmt.Errorf("pricing tier input price is required")
					}
					if _, exists := tier["output_price"]; !exists {
						return fmt.Errorf("pricing tier output price is required")
					}
				}
			}
			continue
		}
		if err := validateExactJSONKeys(members, "status", "value"); err != nil {
			return err
		}
		if _, exists := members["status"]; !exists {
			return fmt.Errorf("%s status is required", name)
		}
		if _, exists := members["value"]; !exists {
			return fmt.Errorf("%s value is required", name)
		}
		if bytes.Equal(bytes.TrimSpace(members["value"]), []byte("null")) {
			return fmt.Errorf("%s value must not be null", name)
		}
	}
	return nil
}

func validateExactJSONKeys(values map[string]json.RawMessage, allowed ...string) error {
	for name := range values {
		found := false
		for _, permitted := range allowed {
			if name == permitted {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("unexpected JSON field")
		}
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
		return fmt.Errorf("unexpected trailing JSON")
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("invalid object key")
			}
			if _, exists := seen[key]; exists {
				return fmt.Errorf("duplicate object key")
			}
			seen[key] = struct{}{}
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
		return fmt.Errorf("invalid JSON delimiter")
	}
}
