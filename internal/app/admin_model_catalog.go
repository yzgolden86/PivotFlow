package app

import (
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol"
	"github.com/yzgolden86/PivotFlow/internal/storage"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

type ModelCatalogResponse struct {
	Version          int                           `json:"version"`
	Items            []model.ModelCatalogFact      `json:"items"`
	Total            int                           `json:"total"`
	Offset           int                           `json:"offset"`
	Limit            int                           `json:"limit"`
	ClientProtocol   string                        `json:"client_protocol,omitempty"`
	TokenID          int64                         `json:"token_id,omitempty"`
	ObservedAt       time.Time                     `json:"observed_at"`
	CatalogFetchedAt time.Time                     `json:"catalog_fetched_at,omitzero"`
	CatalogSource    string                        `json:"catalog_source"`
	Providers        []string                      `json:"providers"`
	Scope            *ModelRouteDiagnosticResponse `json:"scope,omitempty"`
}

func (s *Server) HandleModelCatalog(c *gin.Context) {
	limit, offset, err := parseModelCatalogPage(c)
	if err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := rejectRepeatedRouteQuery(c); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}
	search := c.Query("search")
	if err := validateRouteText(search, 512, "search"); err != nil {
		RespondErrorMsg(c, http.StatusBadRequest, err.Error())
		return
	}
	provider := strings.TrimSpace(c.Query("provider"))
	if err := validateRouteText(provider, 128, "provider"); err != nil {
		RespondErrorMsg(c, 400, err.Error())
		return
	}
	pricingStatus := strings.TrimSpace(c.Query("pricing_status"))
	clientProtocol := strings.TrimSpace(c.Query("client_protocol"))
	if c.Request.URL.Query().Has("client_protocol") && !protocol.IsValid(protocol.Protocol(clientProtocol)) {
		RespondErrorMsg(c, http.StatusBadRequest, "invalid client_protocol")
		return
	}
	tokenID := int64(0)
	if raw := strings.TrimSpace(c.Query("token_id")); c.Request.URL.Query().Has("token_id") {
		tokenID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || tokenID <= 0 {
			RespondErrorMsg(c, http.StatusBadRequest, "invalid token_id")
			return
		}
		if _, err := s.store.GetAuthToken(c.Request.Context(), tokenID); err != nil {
			if errors.Is(err, model.ErrAuthTokenNotFound) {
				RespondErrorMsg(c, http.StatusNotFound, "routing_token_not_found")
				return
			}
			RespondErrorMsg(c, http.StatusInternalServerError, "routing_storage_unavailable")
			return
		}
	}

	selectedModel := c.Query("model")
	if err := validateRouteText(selectedModel, 512, "model"); err != nil {
		RespondErrorMsg(c, 400, err.Error())
		return
	}
	if (clientProtocol != "" || tokenID > 0 || c.Request.URL.Query().Has("model")) && strings.TrimSpace(selectedModel) == "" {
		RespondErrorMsg(c, 400, "model is required for scoped observation")
		return
	}
	capability, source := c.Query("capability"), c.Query("source")
	if !validCatalogFilter(pricingStatus, "known", "stale", "unknown", "conflict") || !validCatalogFilter(capability, "tools", "structured_output", "reasoning", "image", "context") || !validCatalogFilter(source, util.ModelCatalogEmbeddedSource, "models.dev", "channel_configuration", "cliproxy_static", "manual_override") {
		RespondErrorMsg(c, 400, "invalid catalog filter")
		return
	}
	freeOnly := false
	if c.Request.URL.Query().Has("free_only") {
		if c.Query("free_only") != "true" && c.Query("free_only") != "false" {
			RespondErrorMsg(c, 400, "invalid free_only")
			return
		}
		freeOnly = c.Query("free_only") == "true"
	}
	for key := range c.Request.URL.Query() {
		switch key {
		case "model", "search", "provider", "pricing_status", "client_protocol", "token_id", "capability", "source", "free_only", "limit", "offset":
		default:
			RespondErrorMsg(c, 400, "unknown catalog query")
			return
		}
	}
	now := time.Now().UTC()
	facts, catalog, err := s.modelCatalogFacts(c, now)
	if err != nil {
		RespondErrorMsg(c, http.StatusInternalServerError, "model_catalog_unavailable")
		return
	}
	filtered := filterModelCatalogFacts(facts, search, provider, pricingStatus)
	selected := make([]model.ModelCatalogFact, 0, len(filtered))
	for _, fact := range filtered {
		if selectedModel != "" && fact.Model != selectedModel {
			continue
		}
		if capability != "" && !catalogHasCapability(fact, capability) {
			continue
		}
		if source != "" && !catalogHasSource(fact, source) {
			continue
		}
		if freeOnly && !catalogHasZeroTokenPrice(fact.Pricing) {
			continue
		}
		selected = append(selected, fact)
	}
	filtered = selected
	providers := []string{}
	providerSet := map[string]bool{}
	for _, fact := range facts {
		if fact.Provider.Value != "" && !providerSet[fact.Provider.Value] {
			providerSet[fact.Provider.Value] = true
			providers = append(providers, fact.Provider.Value)
		}
	}
	sort.Strings(providers)
	var scope *ModelRouteDiagnosticResponse
	if selectedModel != "" {
		if clientProtocol == "" {
			clientProtocol = string(protocol.OpenAI)
		}
		diagnostic, scopeErr := s.buildModelCatalogDiagnostics(c.Request.Context(), selectedModel, clientProtocol, tokenID)
		if scopeErr != nil {
			respondModelRouteError(c, scopeErr)
			return
		}
		scope = &ModelRouteDiagnosticResponse{Version: 1, ObservedAt: diagnostic.ObservedAt, Model: selectedModel, ClientProtocol: clientProtocol, CanonicalModel: diagnostic.CanonicalModel, GroupNames: diagnostic.GroupNames, GroupNameCount: diagnostic.GroupNameCount, Token: diagnostic.Token, Policy: diagnostic.Policy, Channels: diagnostic.Related[:min(len(diagnostic.Related), 20)], Total: len(diagnostic.Related), Limit: 20, Summary: diagnostic.ModelSummary, Warnings: diagnostic.Warnings}
	}
	start := min(offset, len(filtered))
	end := min(start+limit, len(filtered))
	RespondJSON(c, http.StatusOK, ModelCatalogResponse{
		Version:          1,
		Items:            filtered[start:end],
		Total:            len(filtered),
		Offset:           offset,
		Limit:            limit,
		ClientProtocol:   clientProtocol,
		TokenID:          tokenID,
		ObservedAt:       now,
		CatalogFetchedAt: catalog.FetchedAt,
		CatalogSource:    catalog.Source,
		Providers:        providers,
		Scope:            scope,
	})
}

func parseModelCatalogPage(c *gin.Context) (limit, offset int, err error) {
	return parseModelRoutePage(c)
}

func (s *Server) modelCatalogFacts(c *gin.Context, now time.Time) ([]model.ModelCatalogFact, *util.ModelCatalogSnapshot, error) {
	catalog := util.CurrentModelCatalogSnapshot()
	configs, err := s.store.ListConfigMetadata(c.Request.Context())
	if err != nil {
		return nil, catalog, err
	}
	observed := make([]ModelCatalogObservedSource, 0)
	for _, cfg := range configs {
		if cfg == nil {
			continue
		}
		for _, entry := range cfg.ModelEntries {
			if strings.TrimSpace(entry.Model) == "" || strings.ContainsAny(entry.Model, "*?") {
				continue
			}
			observed = append(observed, ModelCatalogObservedSource{Model: entry.Model, ObservedAt: cfg.UpdatedAt.Time, ChannelID: cfg.ID, Enabled: cfg.Enabled && !entry.Disabled})
		}
	}
	var aliases []model.ModelAliasGroup
	if index := s.modelAliases.snapshot(); index != nil {
		aliases = index.groups
	}
	facts := ProjectModelCatalog(ModelCatalogProjectionInput{
		Now:            now,
		Official:       catalog.Models,
		OfficialSource: catalog.Source,
		FetchedAt:      catalog.FetchedAt,
		Observed:       observed,
		Aliases:        aliases,
	})
	overrides, err := storage.ReadModelCatalogOverrides(c.Request.Context(), s.store)
	if err != nil {
		return nil, catalog, err
	}
	return ApplyModelCatalogOverrides(facts, overrides, now), catalog, nil
}

func filterModelCatalogFacts(facts []model.ModelCatalogFact, search, provider, pricingStatus string) []model.ModelCatalogFact {
	needle := strings.ToLower(strings.TrimSpace(search))
	result := make([]model.ModelCatalogFact, 0, len(facts))
	for _, fact := range facts {
		if provider != "" && !strings.EqualFold(provider, fact.Provider.Value) {
			continue
		}
		if pricingStatus != "" && string(fact.Pricing.Status) != pricingStatus {
			continue
		}
		if needle != "" {
			matched := strings.Contains(strings.ToLower(fact.Model), needle) || strings.Contains(strings.ToLower(fact.CanonicalModel), needle)
			for _, alias := range fact.SearchNames {
				matched = matched || strings.Contains(strings.ToLower(alias), needle)
			}
			if !matched {
				continue
			}
		}
		result = append(result, fact)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Model < result[j].Model })
	return result
}

func validCatalogFilter(value string, allowed ...string) bool {
	if value == "" {
		return true
	}
	for _, candidate := range allowed {
		if value == candidate {
			return true
		}
	}
	return false
}

func catalogHasCapability(fact model.ModelCatalogFact, capability string) bool {
	var field model.CatalogField[bool]
	switch capability {
	case "tools":
		field = fact.Capabilities.Tools
	case "structured_output":
		field = fact.Capabilities.StructuredOutput
	case "reasoning":
		field = fact.Capabilities.Reasoning
	case "context":
		return fact.Capabilities.ContextTokens.Status == model.CatalogFieldKnown && fact.Capabilities.ContextTokens.Value > 0
	case "image":
		if fact.Capabilities.InputModalities.Status != model.CatalogFieldKnown {
			return false
		}
		for _, modality := range fact.Capabilities.InputModalities.Value {
			if modality == "image" {
				return true
			}
		}
		return false
	default:
		return false
	}
	return field.Status == model.CatalogFieldKnown && field.Value
}

func catalogHasSource(fact model.ModelCatalogFact, source string) bool {
	for _, evidence := range fact.Sources {
		if evidence.Source == source {
			return true
		}
	}
	return false
}

func catalogHasZeroTokenPrice(price model.ModelPricingFacts) bool {
	if price.Status != model.CatalogFieldKnown || price.Kind != "token" || price.InputPrice == nil || price.OutputPrice == nil || *price.InputPrice != 0 || *price.OutputPrice != 0 {
		return false
	}
	if price.CacheReadPrice != nil && *price.CacheReadPrice != 0 {
		return false
	}
	if price.CacheWritePrice != nil && *price.CacheWritePrice != 0 {
		return false
	}
	for _, tier := range price.Tiers {
		if tier.InputPrice != 0 || tier.OutputPrice != 0 || (tier.CacheReadPrice != nil && *tier.CacheReadPrice != 0) {
			return false
		}
	}
	return true
}
