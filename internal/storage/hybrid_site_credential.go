package storage

import (
	"context"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (h *HybridStore) CompareAndSwapSiteAccountCredential(ctx context.Context, id int64, previousCiphertext, credentialType, ciphertext, keyVersion string) (bool, error) {
	return h.mysql.CompareAndSwapSiteAccountCredential(ctx, id, previousCiphertext, credentialType, ciphertext, keyVersion)
}

func (h *HybridStore) ClaimSiteCredentialExchange(ctx context.Context, v *model.SiteCredentialExchange) (bool, error) {
	return h.mysql.ClaimSiteCredentialExchange(ctx, v)
}
func (h *HybridStore) GetSiteCredentialExchange(ctx context.Context, id int64, generation string) (*model.SiteCredentialExchange, error) {
	return h.mysql.GetSiteCredentialExchange(ctx, id, generation)
}
func (h *HybridStore) ListUnresolvedSiteCredentialExchanges(ctx context.Context, id int64, previousCiphertext string) ([]*model.SiteCredentialExchange, error) {
	return h.mysql.ListUnresolvedSiteCredentialExchanges(ctx, id, previousCiphertext)
}
func (h *HybridStore) SaveSiteCredentialExchangeOutcome(ctx context.Context, v *model.SiteCredentialExchange) error {
	return h.mysql.SaveSiteCredentialExchangeOutcome(ctx, v)
}
func (h *HybridStore) RecordSiteCredentialRefreshAttempt(ctx context.Context, id, at int64, status, code string) error {
	return h.mysql.RecordSiteCredentialRefreshAttempt(ctx, id, at, status, code)
}
