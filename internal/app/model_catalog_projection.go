package app

import (
	"sort"
	"strings"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/protocol/cliproxy/registry"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

type ModelCatalogObservedSource struct {
	Model      string
	Provider   string
	ObservedAt time.Time
	ChannelID  int64
	Enabled    bool
}

type ModelCatalogProjectionInput struct {
	Now      time.Time
	Official []util.ModelCatalogEntry
	// OfficialSource labels the evidence attached to official entries. Existing
	// callers that omit it continue to describe models.dev snapshots.
	OfficialSource string
	Observed       []ModelCatalogObservedSource
	Aliases        []model.ModelAliasGroup
	FetchedAt      time.Time
}

func ProjectModelCatalog(input ModelCatalogProjectionInput) []model.ModelCatalogFact {
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	officialSource := strings.TrimSpace(input.OfficialSource)
	// A cache snapshot is still a persisted copy of models.dev. Keep the
	// transport origin in the response metadata, but do not turn it into a new
	// evidence source that frontend filters and labels do not understand.
	if officialSource == "" || officialSource == "cache" {
		officialSource = "models.dev"
	}
	groups := make(map[string]model.ModelAliasGroup)
	for _, group := range model.NormalizeModelAliasGroups(input.Aliases) {
		if group.Enabled {
			groups[group.Canonical] = group
			for _, alias := range group.Aliases {
				groups[alias] = group
			}
		}
	}

	states := make(map[string]*sourceState)
	ensure := func(name string) *sourceState {
		key := strings.TrimSpace(name)
		state := states[key]
		if state == nil {
			state = &sourceState{model: key}
			states[key] = state
		}
		return state
	}
	for index := range input.Official {
		entry := input.Official[index]
		state := ensure(entry.ID)
		state.official = &entry
		state.fetchedAt = input.FetchedAt
		state.source = officialSource
		state.stale = officialSource != util.ModelCatalogEmbeddedSource &&
			(input.FetchedAt.IsZero() || now.Sub(input.FetchedAt) > 30*24*time.Hour || input.FetchedAt.After(now.Add(5*time.Minute)))
		state.provider = strings.TrimSpace(entry.Provider)
	}
	for _, observed := range input.Observed {
		if strings.TrimSpace(observed.Model) == "" {
			continue
		}
		state := ensure(observed.Model)
		state.observed = append(state.observed, observed)
		if state.provider == "" {
			state.provider = strings.TrimSpace(observed.Provider)
		}
	}

	facts := make([]model.ModelCatalogFact, 0, len(states))
	for _, state := range states {
		fact := model.ModelCatalogFact{Model: state.model, CanonicalModel: state.model}
		if group, ok := groups[state.model]; ok {
			fact.CanonicalModel = group.Canonical
			fact.AliasCount = len(group.Aliases)
			fact.SearchNames = append([]string{group.Canonical}, group.Aliases...)
			fact.Aliases = append([]string(nil), group.Aliases[:min(8, len(group.Aliases))]...)
		}
		fact.Provider = providerFact(state, fact.Model)
		fact.Pricing = pricingFact(state)
		fact.Capabilities = capabilityFacts(state)
		if state.official != nil {
			fact.VariantFamily = state.official.Family
			fact.Sources = append(fact.Sources, model.CatalogEvidence{Source: officialSource, ObservedAt: input.FetchedAt, Stale: state.stale, Detail: state.official.ID})
		}
		fact.Sources = append(fact.Sources, fact.Capabilities.TranslationThinking.Evidence...)
		configured := make(map[int64]bool)
		enabled := make(map[int64]bool)
		for _, observation := range state.observed {
			if observation.ChannelID > 0 {
				configured[observation.ChannelID] = true
				if observation.Enabled {
					enabled[observation.ChannelID] = true
				}
			}
		}
		fact.ConfiguredChannels, fact.EnabledChannels = len(configured), len(enabled)
		if len(state.observed) > 0 {
			latest := time.Time{}
			for _, observation := range state.observed {
				if observation.ObservedAt.After(latest) {
					latest = observation.ObservedAt
				}
			}
			fact.Sources = append(fact.Sources, model.CatalogEvidence{Source: "channel_configuration", ObservedAt: latest})
		}
		facts = append(facts, fact)
	}
	sort.Slice(facts, func(i, j int) bool { return facts[i].Model < facts[j].Model })
	return model.CloneModelCatalogFacts(facts)
}

func providerFact(state *sourceState, modelName string) model.CatalogField[string] {
	value := state.provider
	if value == "" {
		return model.CatalogField[string]{Status: model.CatalogFieldUnknown}
	}
	fact := model.CatalogField[string]{Value: value, Status: model.CatalogFieldKnown}
	if state.official != nil && state.stale {
		fact.Status = model.CatalogFieldStale
	}
	for _, observed := range state.observed {
		if strings.TrimSpace(observed.Provider) != "" {
			if !strings.EqualFold(observed.Provider, value) {
				fact.Status = model.CatalogFieldConflict
			}
			fact.Evidence = append(fact.Evidence, model.CatalogEvidence{Source: "channel_configuration", ObservedAt: observed.ObservedAt, Detail: observed.Provider})
		}
	}
	if state.official != nil {
		fact.Evidence = append(fact.Evidence, model.CatalogEvidence{Source: state.evidenceSource(), ObservedAt: state.fetchedAt, Stale: state.stale, Detail: modelName})
	}
	return fact
}

func pricingFact(state *sourceState) model.ModelPricingFacts {
	if state.official == nil {
		return model.ModelPricingFacts{Status: model.CatalogFieldUnknown, Kind: "unknown", Tiers: []model.CatalogPriceTier{}}
	}
	entry := state.official
	pricing := model.ModelPricingFacts{
		Status:      model.CatalogFieldKnown,
		Currency:    "USD",
		Kind:        "token",
		InputPrice:  catalogPriceValue(entry.Pricing.InputPrice),
		OutputPrice: catalogPriceValue(entry.Pricing.OutputPrice),
		Sources:     []model.CatalogEvidence{{Source: state.evidenceSource(), ObservedAt: state.fetchedAt, Detail: entry.ID}},
		ObservedAt:  state.fetchedAt,
		Tiers:       []model.CatalogPriceTier{},
	}
	if entry.Pricing.HasCacheReadPrice {
		pricing.CacheReadPrice = catalogPriceValue(entry.Pricing.CacheReadPrice)
	}
	for _, tier := range entry.Pricing.TokenPricingTiers {
		view := model.CatalogPriceTier{MaxInputTokens: tier.MaxInputTokens, InputPrice: tier.InputPrice, OutputPrice: tier.OutputPrice}
		if tier.HasCacheReadPrice {
			view.CacheReadPrice = catalogPriceValue(tier.CacheReadPrice)
		}
		pricing.Tiers = append(pricing.Tiers, view)
	}
	if entry.Pricing.FixedCostPerRequest > 0 {
		pricing.Kind = "mixed"
		pricing.PerCallPrice = catalogPriceValue(entry.Pricing.FixedCostPerRequest)
	}
	if state.stale {
		pricing.Status = model.CatalogFieldStale
		pricing.Stale = true
		pricing.Sources[0].Stale = true
	}
	return pricing
}

func capabilityFacts(state *sourceState) model.ModelCapabilities {
	facts := model.ModelCapabilities{
		InputModalities:     model.CatalogField[[]string]{Status: model.CatalogFieldUnknown},
		OutputModalities:    model.CatalogField[[]string]{Status: model.CatalogFieldUnknown},
		ContextTokens:       model.CatalogField[int]{Status: model.CatalogFieldUnknown},
		MaxOutputTokens:     model.CatalogField[int]{Status: model.CatalogFieldUnknown},
		Tools:               model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
		StructuredOutput:    model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
		Reasoning:           model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
		TranslationThinking: model.CatalogField[bool]{Status: model.CatalogFieldUnknown},
	}
	if entry := state.official; entry != nil {
		evidence := []model.CatalogEvidence{{Source: state.evidenceSource(), ObservedAt: state.fetchedAt, Stale: state.stale, Detail: entry.ID}}
		if len(entry.InputModalities) > 0 {
			facts.InputModalities = model.CatalogField[[]string]{Value: append([]string(nil), entry.InputModalities...), Status: model.CatalogFieldKnown, Evidence: append([]model.CatalogEvidence(nil), evidence...)}
		}
		if len(entry.OutputModalities) > 0 {
			facts.OutputModalities = model.CatalogField[[]string]{Value: append([]string(nil), entry.OutputModalities...), Status: model.CatalogFieldKnown, Evidence: append([]model.CatalogEvidence(nil), evidence...)}
		}
		if entry.ContextTokens != nil && *entry.ContextTokens > 0 {
			facts.ContextTokens = model.CatalogField[int]{Value: *entry.ContextTokens, Status: model.CatalogFieldKnown, Evidence: append([]model.CatalogEvidence(nil), evidence...)}
		}
		if entry.MaxOutputTokens != nil && *entry.MaxOutputTokens > 0 {
			facts.MaxOutputTokens = model.CatalogField[int]{Value: *entry.MaxOutputTokens, Status: model.CatalogFieldKnown, Evidence: append([]model.CatalogEvidence(nil), evidence...)}
		}
		facts.Tools = catalogBooleanFact(entry.Tools, evidence)
		facts.StructuredOutput = catalogBooleanFact(entry.StructuredOutput, evidence)
		facts.Reasoning = catalogBooleanFact(entry.Reasoning, evidence)
		if state.stale {
			markCatalogFieldStale(&facts.InputModalities)
			markCatalogFieldStale(&facts.OutputModalities)
			markCatalogFieldStale(&facts.ContextTokens)
			markCatalogFieldStale(&facts.MaxOutputTokens)
			markCatalogFieldStale(&facts.Tools)
			markCatalogFieldStale(&facts.StructuredOutput)
			markCatalogFieldStale(&facts.Reasoning)
		}
	}
	provider := ""
	switch state.provider {
	case "openai":
		provider = "codex"
	case "anthropic":
		provider = "claude"
	case "google":
		provider = "gemini"
	}
	info := registry.LookupModelInfo(state.model, provider)
	if info != nil && info.ID == state.model && info.Thinking != nil {
		facts.TranslationThinking = model.CatalogField[bool]{Value: true, Status: model.CatalogFieldKnown, Evidence: []model.CatalogEvidence{{Source: "cliproxy_static", Detail: "2b9a9d23d2226efdea25d9710f217208cb52ff8b"}}}
	}
	return facts
}

func catalogBooleanFact(value *bool, evidence []model.CatalogEvidence) model.CatalogField[bool] {
	if value == nil {
		return model.CatalogField[bool]{Status: model.CatalogFieldUnknown}
	}
	status := model.CatalogFieldUnsupported
	if *value {
		status = model.CatalogFieldKnown
	}
	return model.CatalogField[bool]{Value: *value, Status: status, Evidence: append([]model.CatalogEvidence(nil), evidence...)}
}

func catalogPriceValue(value float64) *float64 { return &value }

func markCatalogFieldStale[T any](field *model.CatalogField[T]) {
	if field.Status != model.CatalogFieldUnknown {
		field.Status = model.CatalogFieldStale
	}
}

type sourceState struct {
	model     string
	provider  string
	official  *util.ModelCatalogEntry
	observed  []ModelCatalogObservedSource
	source    string
	fetchedAt time.Time
	stale     bool
}

func (s *sourceState) evidenceSource() string {
	if s != nil && s.source != "" {
		return s.source
	}
	return "models.dev"
}
