package storage

import (
	"context"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (h *HybridStore) ListConfigMetadata(ctx context.Context) ([]*model.Config, error) {
	return h.mysql.ListConfigMetadata(ctx)
}

func (h *HybridStore) GetAllAPIKeyMetadata(ctx context.Context) (map[int64][]*model.APIKey, error) {
	return h.mysql.GetAllAPIKeyMetadata(ctx)
}

func (c *ChannelCache) ReadOnlyConfigMetadataSnapshot() []*model.Config {
	c.mutex.RLock()
	defer c.mutex.RUnlock()
	configs := deepCopyConfigs(c.allChannels)
	for _, cfg := range configs {
		if cfg != nil {
			cfg.OAuthCredential = ""
		}
	}
	return configs
}
