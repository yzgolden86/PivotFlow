package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
)

const (
	modelRoutePolicyAPIVersion          = 1
	modelRoutePolicyRequestBodyMaxBytes = 32 << 10
)

type ModelRoutePolicyView struct {
	Version        int                     `json:"version"`
	Model          string                  `json:"model"`
	CanonicalModel string                  `json:"canonical_model"`
	Revision       string                  `json:"revision"`
	Policy         *model.ModelRoutePolicy `json:"policy"`
	Defaults       model.ModelRoutePolicy  `json:"defaults"`
}

type modelRoutePolicySaveRequest struct {
	Model             string                         `json:"model"`
	Mode              string                         `json:"mode"`
	Preset            string                         `json:"preset"`
	MinSamples        int                            `json:"min_samples"`
	HysteresisPercent *float64                       `json:"hysteresis_percent"`
	Weights           []model.ModelRoutePolicyWeight `json:"weights"`
	ExpectedRevision  string                         `json:"expected_revision"`
}

var errModelRoutePolicySettingUnavailable = errors.New("model route policy setting unavailable")

func modelRoutePolicyDefaults() model.ModelRoutePolicy {
	return model.ModelRoutePolicy{
		Mode:              model.ModelRoutePolicyModeShadow,
		Preset:            model.ModelRoutePolicyPresetBalanced,
		MinSamples:        model.DefaultModelRoutePolicyMinSamples,
		HysteresisPercent: model.DefaultModelRoutePolicyHysteresisPercent,
	}
}

func (s *Server) routePolicyCanonicalModel(name string) string {
	if s != nil && s.modelAliases != nil {
		return s.modelAliases.canonicalModelFor(name)
	}
	return name
}

func (s *Server) readModelRoutePolicySetting(ctx context.Context) (string, []model.ModelRoutePolicy, error) {
	if s == nil || s.configService == nil {
		return "", nil, errModelRoutePolicySettingUnavailable
	}
	setting, err := s.configService.GetSettingFresh(ctx, model.ModelRoutePoliciesSettingKey)
	if err != nil {
		return "", nil, err
	}
	if setting == nil {
		return "", nil, errModelRoutePolicySettingUnavailable
	}
	var policies []model.ModelRoutePolicy
	if err := json.Unmarshal([]byte(setting.Value), &policies); err != nil {
		return "", nil, fmt.Errorf("decode model route policies: %w", err)
	}
	if len(policies) > model.MaxModelRoutePolicies {
		return "", nil, fmt.Errorf("model route policy count exceeds %d", model.MaxModelRoutePolicies)
	}
	normalized := model.NormalizeModelRoutePolicies(policies)
	if len(normalized) != len(policies) {
		return "", nil, errors.New("model route policies contain invalid or duplicate entries")
	}
	return setting.Value, normalized, nil
}

func modelRoutePolicyView(s *Server, requested, canonical, revision string, policies []model.ModelRoutePolicy) ModelRoutePolicyView {
	view := ModelRoutePolicyView{
		Version:        modelRoutePolicyAPIVersion,
		Model:          requested,
		CanonicalModel: canonical,
		Revision:       revision,
		Defaults:       modelRoutePolicyDefaults(),
	}
	if policy, ok := model.ModelRoutePolicyFor(policies, canonical); ok {
		view.Policy = &policy
	}
	return view
}

func respondModelRoutePolicyError(c *gin.Context, err error) {
	log.Printf("[WARN] 模型组路由实验读写失败: %v", err)
	RespondErrorMsg(c, http.StatusInternalServerError, "model_route_policy_unavailable")
}

func respondModelRoutePolicyConflict(c *gin.Context, revision string) {
	RespondErrorWithData(c, http.StatusConflict, "model_route_policy_revision_conflict", gin.H{
		"current_revision": revision,
	})
}

func (s *Server) HandleGetModelRoutePolicy(c *gin.Context) {
	if err := rejectRepeatedRouteQuery(c); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}
	requested := c.Query("model")
	if err := validateRouteText(requested, 512, "model"); err != nil || strings.TrimSpace(requested) == "" {
		RespondErrorMsg(c, http.StatusBadRequest, "model is required")
		return
	}
	raw, policies, err := s.readModelRoutePolicySetting(c.Request.Context())
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	canonical := s.routePolicyCanonicalModel(requested)
	RespondJSON(c, http.StatusOK, modelRoutePolicyView(s, requested, canonical, settingRevision(model.ModelRoutePoliciesSettingKey, raw), policies))
}

func (s *Server) HandleSaveModelRoutePolicy(c *gin.Context) {
	req, err := decodeModelRoutePolicySaveRequest(c)
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid model route policy")
		return
	}
	if err := validateRouteText(req.Model, 512, "model"); err != nil || strings.TrimSpace(req.Model) == "" {
		RespondErrorMsg(c, http.StatusBadRequest, "model is required")
		return
	}
	expectedRevision := strings.TrimSpace(req.ExpectedRevision)
	if expectedRevision == "" {
		RespondErrorMsg(c, http.StatusBadRequest, "expected_revision is required")
		return
	}
	hysteresisPercent := model.DefaultModelRoutePolicyHysteresisPercent
	if req.HysteresisPercent != nil {
		hysteresisPercent = *req.HysteresisPercent
	}
	policy, err := (model.ModelRoutePolicy{
		Model:             req.Model,
		Mode:              req.Mode,
		Preset:            req.Preset,
		MinSamples:        req.MinSamples,
		HysteresisPercent: hysteresisPercent,
		Weights:           req.Weights,
	}).Normalize()
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}
	canonical := s.routePolicyCanonicalModel(policy.Model)
	if canonical == "*" {
		RespondErrorMsg(c, http.StatusBadRequest, "wildcard model cannot have a group policy")
		return
	}
	policy.Model = canonical

	unlockWrite := s.modelRoutePolicies.beginWrite()
	defer unlockWrite()
	raw, policies, err := s.readModelRoutePolicySetting(c.Request.Context())
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	currentRevision := settingRevision(model.ModelRoutePoliciesSettingKey, raw)
	if expectedRevision != currentRevision {
		respondModelRoutePolicyConflict(c, currentRevision)
		return
	}

	next := make([]model.ModelRoutePolicy, 0, len(policies)+1)
	for _, existing := range policies {
		if strings.EqualFold(existing.Model, canonical) {
			continue
		}
		next = append(next, existing)
	}
	next = append(next, policy)
	next = model.NormalizeModelRoutePolicies(next)
	if len(next) > model.MaxModelRoutePolicies {
		RespondErrorMsg(c, http.StatusBadRequest, "too many model route policies")
		return
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	updated, err := s.configService.CompareAndSwapSetting(c.Request.Context(), model.ModelRoutePoliciesSettingKey, raw, string(encoded))
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	if !updated {
		latestRaw, _, readErr := s.readModelRoutePolicySetting(c.Request.Context())
		if readErr != nil {
			respondModelRoutePolicyError(c, readErr)
			return
		}
		respondModelRoutePolicyConflict(c, settingRevision(model.ModelRoutePoliciesSettingKey, latestRaw))
		return
	}
	s.modelRoutePolicies.replaceLocked(next)
	if err := s.configService.RefreshSetting(c.Request.Context(), model.ModelRoutePoliciesSettingKey); err != nil {
		log.Printf("[WARN] 模型组路由实验已保存，但运行时配置缓存刷新失败: %v", err)
	}
	RespondJSON(c, http.StatusOK, modelRoutePolicyView(s, policy.Model, canonical, settingRevision(model.ModelRoutePoliciesSettingKey, string(encoded)), next))
}

func decodeModelRoutePolicySaveRequest(c *gin.Context) (modelRoutePolicySaveRequest, error) {
	var request modelRoutePolicySaveRequest
	if c == nil || c.Request == nil || c.Request.Body == nil {
		return request, errors.New("request body is required")
	}
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, modelRoutePolicyRequestBodyMaxBytes+1))
	if err != nil || len(body) == 0 || len(body) > modelRoutePolicyRequestBodyMaxBytes {
		return request, errors.New("invalid request body size")
	}
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return request, err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return request, errors.New("unexpected trailing JSON")
	}
	return request, nil
}

func (s *Server) HandleDeleteModelRoutePolicy(c *gin.Context) {
	if err := rejectRepeatedRouteQuery(c); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}
	requested := c.Query("model")
	if err := validateRouteText(requested, 512, "model"); err != nil || strings.TrimSpace(requested) == "" {
		RespondErrorMsg(c, http.StatusBadRequest, "model is required")
		return
	}
	expectedRevision := strings.TrimSpace(c.Query("expected_revision"))
	if expectedRevision == "" {
		RespondErrorMsg(c, http.StatusBadRequest, "expected_revision is required")
		return
	}
	canonical := s.routePolicyCanonicalModel(requested)
	unlockWrite := s.modelRoutePolicies.beginWrite()
	defer unlockWrite()
	raw, policies, err := s.readModelRoutePolicySetting(c.Request.Context())
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	currentRevision := settingRevision(model.ModelRoutePoliciesSettingKey, raw)
	if expectedRevision != currentRevision {
		respondModelRoutePolicyConflict(c, currentRevision)
		return
	}
	next := make([]model.ModelRoutePolicy, 0, len(policies))
	removed := false
	for _, existing := range policies {
		if strings.EqualFold(existing.Model, canonical) {
			removed = true
			continue
		}
		next = append(next, existing)
	}
	if !removed {
		RespondJSON(c, http.StatusOK, modelRoutePolicyView(s, requested, canonical, currentRevision, policies))
		return
	}
	sort.Slice(next, func(i, j int) bool {
		return strings.ToLower(next[i].Model) < strings.ToLower(next[j].Model)
	})
	encoded, err := json.Marshal(next)
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	updated, err := s.configService.CompareAndSwapSetting(c.Request.Context(), model.ModelRoutePoliciesSettingKey, raw, string(encoded))
	if err != nil {
		respondModelRoutePolicyError(c, err)
		return
	}
	if !updated {
		latestRaw, _, readErr := s.readModelRoutePolicySetting(c.Request.Context())
		if readErr != nil {
			respondModelRoutePolicyError(c, readErr)
			return
		}
		respondModelRoutePolicyConflict(c, settingRevision(model.ModelRoutePoliciesSettingKey, latestRaw))
		return
	}
	s.modelRoutePolicies.replaceLocked(next)
	if err := s.configService.RefreshSetting(c.Request.Context(), model.ModelRoutePoliciesSettingKey); err != nil {
		log.Printf("[WARN] 模型组路由实验已恢复全局策略，但运行时配置缓存刷新失败: %v", err)
	}
	RespondJSON(c, http.StatusOK, modelRoutePolicyView(s, requested, canonical, settingRevision(model.ModelRoutePoliciesSettingKey, string(encoded)), next))
}
