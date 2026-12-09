package storage

import (
	"context"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (h *HybridStore) GetOAuthConfig(ctx context.Context, id int64) (*model.Config, error) {
	return h.mysql.GetOAuthConfig(ctx, id)
}
func (h *HybridStore) ClaimChannelCredentialExchange(ctx context.Context, v *model.ChannelCredentialExchange) (bool, error) {
	return h.mysql.ClaimChannelCredentialExchange(ctx, v)
}
func (h *HybridStore) GetChannelCredentialExchange(ctx context.Context, id int64, g string) (*model.ChannelCredentialExchange, error) {
	return h.mysql.GetChannelCredentialExchange(ctx, id, g)
}
func (h *HybridStore) ListPendingChannelCredentialExchanges(ctx context.Context, id int64) ([]*model.ChannelCredentialExchange, error) {
	return h.mysql.ListPendingChannelCredentialExchanges(ctx, id)
}
func (h *HybridStore) SaveChannelCredentialExchangeOutcome(ctx context.Context, v *model.ChannelCredentialExchange) error {
	return h.mysql.SaveChannelCredentialExchangeOutcome(ctx, v)
}
func (h *HybridStore) CompareAndSwapOAuthCredential(ctx context.Context, id int64, auth, previous, next string) (bool, error) {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()
	changed, err := h.mysql.CompareAndSwapOAuthCredential(ctx, id, auth, previous, next)
	if err == nil && changed {
		h.syncToSQLite("CompareAndSwapOAuthCredential", func() error { return h.sqlite.UpdateOAuthCredential(ctx, id, next) })
	}
	return changed, err
}
func (h *HybridStore) CompareAndSwapOAuthModels(ctx context.Context, previous *model.Config, next []model.ModelEntry, scheduled string) (bool, error) {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()
	changed, err := h.mysql.CompareAndSwapOAuthModels(ctx, previous, next, scheduled)
	if err == nil && changed {
		h.syncToSQLite("CompareAndSwapOAuthModels", func() error {
			config, err := h.mysql.GetConfig(ctx, previous.ID)
			if err != nil {
				return err
			}
			_, err = h.sqlite.UpdateConfig(ctx, previous.ID, config)
			return err
		})
	}
	return changed, err
}
