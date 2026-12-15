package app

import (
	"context"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (s *Server) buildModelCatalogDiagnostics(ctx context.Context, modelName, clientProtocol string, tokenID int64) (RouteDiagnosticResponse, error) {
	configs, err := s.store.ListConfigMetadata(ctx)
	if err != nil {
		return RouteDiagnosticResponse{}, err
	}
	keys, err := s.store.GetAllAPIKeyMetadata(ctx)
	if err != nil {
		return RouteDiagnosticResponse{}, err
	}
	if keys == nil {
		keys = make(map[int64][]*model.APIKey)
	}
	runtimeConfigs := make(map[int64]*model.Config)
	if cache := s.getChannelCache(); cache != nil {
		for _, cfg := range cache.ReadOnlyConfigMetadataSnapshot() {
			if cfg != nil {
				runtimeConfigs[cfg.ID] = cfg
			}
		}
		for id, cachedKeys := range cache.ReadOnlyAPIKeySnapshot() {
			for _, key := range cachedKeys {
				if key != nil {
					key.APIKey = ""
				}
			}
			keys[id] = cachedKeys
		}
	}
	source := make([]*model.Config, 0, len(configs))
	for _, cfg := range configs {
		if cfg == nil {
			continue
		}
		if cached := runtimeConfigs[cfg.ID]; cached != nil {
			cfg = cached
		}
		source = append(source, cfg)
	}
	byModel := func(name string, aliases *modelAliasRegistry) ([]*model.Config, error) {
		return filterConfigs(source, func(cfg *model.Config) bool {
			if cfg == nil || !cfg.Enabled {
				return false
			}
			if name == "*" {
				return true
			}
			for _, exact := range aliases.namesFor(name) {
				if routeDiagnosticExactModelMatch(cfg, exact) {
					return true
				}
			}
			return false
		}), nil
	}
	view, err := s.collectModelRouteSelectionWithReaders(ctx, modelName, clientProtocol, byModel, func(context.Context) ([]*model.Config, error) { return source, nil })
	if err != nil {
		return RouteDiagnosticResponse{}, err
	}
	return s.projectRouteDiagnostics(ctx, 0, modelName, clientProtocol, tokenID, configs, keys, view)
}
