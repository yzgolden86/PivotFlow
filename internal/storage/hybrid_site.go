package storage

import (
	"context"
	"log"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

// Site control-plane data is authoritative in the primary database in hybrid
// mode. Keeping it together avoids exposing partially synchronized credentials;
// SQLite-only deployments use SQLStore directly and retain local performance.
func (h *HybridStore) ListSites(ctx context.Context, f model.SiteListFilter) ([]*model.Site, error) {
	return h.mysql.ListSites(ctx, f)
}
func (h *HybridStore) GetSite(ctx context.Context, id int64) (*model.Site, error) {
	return h.mysql.GetSite(ctx, id)
}
func (h *HybridStore) CreateSite(ctx context.Context, v *model.Site) (*model.Site, error) {
	return h.mysql.CreateSite(ctx, v)
}
func (h *HybridStore) UpdateSite(ctx context.Context, id int64, v *model.Site) (*model.Site, error) {
	return h.mysql.UpdateSite(ctx, id, v)
}
func (h *HybridStore) UpdateSiteCheckinMethod(ctx context.Context, siteID int64, method string, checkedAt int64) error {
	return h.mysql.UpdateSiteCheckinMethod(ctx, siteID, method, checkedAt)
}
func (h *HybridStore) DeleteSite(ctx context.Context, id int64) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	accounts, err := h.mysql.ListSiteAccounts(ctx, id, true)
	if err != nil {
		return err
	}
	accountIDs := make(map[int64]struct{}, len(accounts))
	for _, account := range accounts {
		accountIDs[account.ID] = struct{}{}
	}
	candidates, err := h.projectedChannelIDs(ctx, accountIDs)
	if err != nil {
		return err
	}
	if err := h.mysql.DeleteSite(ctx, id); err != nil {
		return err
	}
	h.deleteProjectedSQLiteCopies(ctx, candidates)
	return nil
}
func (h *HybridStore) ListSiteAccounts(ctx context.Context, id int64, d bool) ([]*model.SiteAccount, error) {
	return h.mysql.ListSiteAccounts(ctx, id, d)
}
func (h *HybridStore) GetSiteAccount(ctx context.Context, id int64) (*model.SiteAccount, error) {
	return h.mysql.GetSiteAccount(ctx, id)
}
func (h *HybridStore) CreateSiteAccount(ctx context.Context, v *model.SiteAccount) (*model.SiteAccount, error) {
	return h.mysql.CreateSiteAccount(ctx, v)
}
func (h *HybridStore) UpdateSiteAccount(ctx context.Context, id int64, v *model.SiteAccount) (*model.SiteAccount, error) {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	return h.mysql.UpdateSiteAccount(ctx, id, v)
}
func (h *HybridStore) UpdateSiteAccountCredential(ctx context.Context, id int64, credentialType, ciphertext, keyVersion string) error {
	return h.mysql.UpdateSiteAccountCredential(ctx, id, credentialType, ciphertext, keyVersion)
}
func (h *HybridStore) RepairSiteAccountCredential(ctx context.Context, id int64, credentialType, ciphertext, keyVersion string) error {
	return h.mysql.RepairSiteAccountCredential(ctx, id, credentialType, ciphertext, keyVersion)
}
func (h *HybridStore) DeleteSiteAccount(ctx context.Context, id int64) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	candidates, err := h.projectedChannelIDs(ctx, map[int64]struct{}{id: {}})
	if err != nil {
		return err
	}
	if err := h.mysql.DeleteSiteAccount(ctx, id); err != nil {
		return err
	}
	h.deleteProjectedSQLiteCopies(ctx, candidates)
	return nil
}

func (h *HybridStore) projectedChannelIDs(ctx context.Context, accountIDs map[int64]struct{}) ([]int64, error) {
	bindings, err := h.mysql.ListSiteChannelBindings(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[int64]struct{})
	result := make([]int64, 0)
	for _, binding := range bindings {
		if _, ok := accountIDs[binding.SiteAccountID]; !ok || binding.Ownership != "projected" || binding.ChannelID <= 0 {
			continue
		}
		if _, ok := seen[binding.ChannelID]; ok {
			continue
		}
		seen[binding.ChannelID] = struct{}{}
		result = append(result, binding.ChannelID)
	}
	return result, nil
}

func (h *HybridStore) deleteProjectedSQLiteCopies(ctx context.Context, candidates []int64) {
	if len(candidates) == 0 {
		return
	}
	remaining, err := h.mysql.ListConfigs(ctx)
	if err != nil {
		log.Printf("[WARN] failed to verify projected channel deletion in primary store: %v", err)
		return
	}
	retained := make(map[int64]struct{}, len(remaining))
	for _, channel := range remaining {
		retained[channel.ID] = struct{}{}
	}
	for _, channelID := range candidates {
		if _, ok := retained[channelID]; ok {
			continue
		}
		id := channelID
		h.syncToSQLite("DeleteProjectedChannel", func() error {
			return h.sqlite.DeleteConfig(ctx, id)
		})
	}
}
func (h *HybridStore) ReplaceSiteAccountModels(ctx context.Context, id int64, v []model.SiteAccountModel) error {
	return h.mysql.ReplaceSiteAccountModels(ctx, id, v)
}
func (h *HybridStore) RestoreSiteAccountModels(ctx context.Context, id int64, v []model.SiteAccountModel) error {
	return h.mysql.RestoreSiteAccountModels(ctx, id, v)
}
func (h *HybridStore) MergeSiteAccountModels(ctx context.Context, id int64, v []model.SiteAccountModel) error {
	return h.mysql.MergeSiteAccountModels(ctx, id, v)
}
func (h *HybridStore) ListSiteAccountModels(ctx context.Context, f model.SiteModelFilter) ([]model.SiteAccountModel, error) {
	return h.mysql.ListSiteAccountModels(ctx, f)
}
func (h *HybridStore) UpsertSiteAccountBalanceSnapshot(ctx context.Context, v *model.SiteAccountBalanceSnapshot) error {
	return h.mysql.UpsertSiteAccountBalanceSnapshot(ctx, v)
}
func (h *HybridStore) ListSiteAccountBalanceSnapshots(ctx context.Context, sinceDay, untilDay string) ([]*model.SiteAccountBalanceSnapshot, error) {
	return h.mysql.ListSiteAccountBalanceSnapshots(ctx, sinceDay, untilDay)
}
func (h *HybridStore) CreateSiteAccountDailyBalance(ctx context.Context, v *model.SiteAccountDailyBalance) (bool, error) {
	return h.mysql.CreateSiteAccountDailyBalance(ctx, v)
}
func (h *HybridStore) UpdateSiteAccountBalance(ctx context.Context, id int64, balance float64, currency string, updatedAt int64) error {
	return h.mysql.UpdateSiteAccountBalance(ctx, id, balance, currency, updatedAt)
}
func (h *HybridStore) CompleteSiteAccountDailyBalance(ctx context.Context, v *model.SiteAccountDailyBalance) (bool, error) {
	return h.mysql.CompleteSiteAccountDailyBalance(ctx, v)
}
func (h *HybridStore) ListSiteAccountDailyBalances(ctx context.Context, sinceDay, untilDay string) ([]*model.SiteAccountDailyBalance, error) {
	return h.mysql.ListSiteAccountDailyBalances(ctx, sinceDay, untilDay)
}
func (h *HybridStore) UpsertSiteAnnouncements(ctx context.Context, v []model.SiteAnnouncement) error {
	return h.mysql.UpsertSiteAnnouncements(ctx, v)
}
func (h *HybridStore) ListSiteAnnouncements(ctx context.Context, f model.SiteAnnouncementFilter) ([]*model.SiteAnnouncement, int, error) {
	return h.mysql.ListSiteAnnouncements(ctx, f)
}
func (h *HybridStore) MarkSiteAnnouncementRead(ctx context.Context, id int64) error {
	return h.mysql.MarkSiteAnnouncementRead(ctx, id)
}
func (h *HybridStore) MarkAllSiteAnnouncementsRead(ctx context.Context, id int64) error {
	return h.mysql.MarkAllSiteAnnouncementsRead(ctx, id)
}
func (h *HybridStore) CreateCheckinRun(ctx context.Context, v *model.CheckinRun) (*model.CheckinRun, error) {
	return h.mysql.CreateCheckinRun(ctx, v)
}
func (h *HybridStore) UpdateCheckinRun(ctx context.Context, v *model.CheckinRun) error {
	return h.mysql.UpdateCheckinRun(ctx, v)
}
func (h *HybridStore) GetCheckinRun(ctx context.Context, id int64) (*model.CheckinRun, error) {
	return h.mysql.GetCheckinRun(ctx, id)
}
func (h *HybridStore) ListCheckinAttempts(ctx context.Context, id int64, limit int) ([]*model.CheckinAttempt, error) {
	return h.mysql.ListCheckinAttempts(ctx, id, limit)
}
func (h *HybridStore) ListCheckinAttemptsBatch(ctx context.Context, ids []int64, limit int) ([]*model.CheckinAttempt, error) {
	return h.mysql.ListCheckinAttemptsBatch(ctx, ids, limit)
}
func (h *HybridStore) CreateCheckinAttempt(ctx context.Context, v *model.CheckinAttempt) (*model.CheckinAttempt, error) {
	return h.mysql.CreateCheckinAttempt(ctx, v)
}
func (h *HybridStore) UpdateCheckinAttempt(ctx context.Context, v *model.CheckinAttempt) error {
	return h.mysql.UpdateCheckinAttempt(ctx, v)
}
func (h *HybridStore) GetDailyCheckinAttempt(ctx context.Context, id int64, day string) (*model.CheckinAttempt, error) {
	return h.mysql.GetDailyCheckinAttempt(ctx, id, day)
}
func (h *HybridStore) CreateSiteTask(ctx context.Context, v *model.SiteTask) error {
	return h.mysql.CreateSiteTask(ctx, v)
}
func (h *HybridStore) UpdateSiteTask(ctx context.Context, v *model.SiteTask) (bool, error) {
	return h.mysql.UpdateSiteTask(ctx, v)
}
func (h *HybridStore) GetSiteTask(ctx context.Context, id string) (*model.SiteTask, error) {
	return h.mysql.GetSiteTask(ctx, id)
}
func (h *HybridStore) CancelSiteTask(ctx context.Context, id string, now int64) (bool, error) {
	return h.mysql.CancelSiteTask(ctx, id, now)
}
func (h *HybridStore) DeleteFinishedSiteTasks(ctx context.Context, before int64, limit int) (int64, error) {
	return h.mysql.DeleteFinishedSiteTasks(ctx, before, limit)
}
func (h *HybridStore) DeleteFinishedCheckinRuns(ctx context.Context, before int64, limit int) (int64, error) {
	return h.mysql.DeleteFinishedCheckinRuns(ctx, before, limit)
}
func (h *HybridStore) DeleteExpiredSiteTaskLeases(ctx context.Context, before int64, limit int) (int64, error) {
	return h.mysql.DeleteExpiredSiteTaskLeases(ctx, before, limit)
}
func (h *HybridStore) AcquireSiteTaskLease(ctx context.Context, k, o string, n, u int64) (bool, error) {
	return h.mysql.AcquireSiteTaskLease(ctx, k, o, n, u)
}
func (h *HybridStore) RenewSiteTaskLease(ctx context.Context, k, o string, u, n int64) (bool, error) {
	return h.mysql.RenewSiteTaskLease(ctx, k, o, u, n)
}
func (h *HybridStore) ReleaseSiteTaskLease(ctx context.Context, k, o string) error {
	return h.mysql.ReleaseSiteTaskLease(ctx, k, o)
}
func (h *HybridStore) GetWebhookConfig(ctx context.Context) (*model.WebhookConfig, error) {
	return h.mysql.GetWebhookConfig(ctx)
}
func (h *HybridStore) UpsertWebhookConfig(ctx context.Context, v *model.WebhookConfig) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	if err := h.mysql.UpsertWebhookConfig(ctx, v); err != nil {
		return err
	}
	h.syncToSQLite("UpsertWebhookConfig", func() error {
		return h.sqlite.UpsertWebhookConfig(ctx, v)
	})
	return nil
}
func (h *HybridStore) GetWebhookEventState(ctx context.Context, key string) (*model.WebhookEventState, error) {
	return h.mysql.GetWebhookEventState(ctx, key)
}
func (h *HybridStore) UpsertWebhookEventState(ctx context.Context, v *model.WebhookEventState) error {
	return h.mysql.UpsertWebhookEventState(ctx, v)
}
func (h *HybridStore) GetBackupConfig(ctx context.Context) (*model.BackupConfig, error) {
	return h.mysql.GetBackupConfig(ctx)
}
func (h *HybridStore) UpsertBackupConfig(ctx context.Context, v *model.BackupConfig) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	if err := h.mysql.UpsertBackupConfig(ctx, v); err != nil {
		return err
	}
	h.syncToSQLite("UpsertBackupConfig", func() error {
		return h.sqlite.UpsertBackupConfig(ctx, v)
	})
	return nil
}
func (h *HybridStore) GetSiteChannelBinding(ctx context.Context, id int64, key string) (*model.SiteChannelBinding, error) {
	return h.mysql.GetSiteChannelBinding(ctx, id, key)
}
func (h *HybridStore) ListSiteChannelBindings(ctx context.Context) ([]*model.SiteChannelBinding, error) {
	return h.mysql.ListSiteChannelBindings(ctx)
}
func (h *HybridStore) RestoreSiteChannelBinding(ctx context.Context, binding *model.SiteChannelBinding) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()
	return h.mysql.RestoreSiteChannelBinding(ctx, binding)
}
func (h *HybridStore) RestoreDisabledSiteChannelBindings(ctx context.Context, channelID int64) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()
	return h.mysql.RestoreDisabledSiteChannelBindings(ctx, channelID)
}
func (h *HybridStore) MarkSiteProjectionManual(ctx context.Context, channelID int64) error {
	return h.mysql.MarkSiteProjectionManual(ctx, channelID)
}
func (h *HybridStore) SetSiteProjectionOwnership(ctx context.Context, channelID int64, ownership string) error {
	return h.mysql.SetSiteProjectionOwnership(ctx, channelID, ownership)
}
func (h *HybridStore) UpsertSiteProjection(ctx context.Context, v model.SiteProjectionInput) (*model.SiteProjectionResult, error) {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	return h.mysql.UpsertSiteProjection(ctx, v)
}

func (h *HybridStore) DeactivateSiteProjectionsExcept(ctx context.Context, siteAccountID int64, activeProjectionKeys []string) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	return h.mysql.DeactivateSiteProjectionsExcept(ctx, siteAccountID, activeProjectionKeys)
}

func (h *HybridStore) PruneSiteProjectionsExcept(ctx context.Context, siteAccountID int64, activeProjectionKeys []string) error {
	h.configurationMu.Lock()
	defer h.configurationMu.Unlock()

	return h.mysql.PruneSiteProjectionsExcept(ctx, siteAccountID, activeProjectionKeys)
}

func (h *HybridStore) ApplySiteOutcome(ctx context.Context, event model.SiteOutcome) error {
	return h.mysql.ApplySiteOutcome(ctx, event)
}
func (h *HybridStore) GetSiteOutcomeReceipt(ctx context.Context, id string) (*model.SiteOutcomeReceipt, error) {
	return h.mysql.GetSiteOutcomeReceipt(ctx, id)
}

func (h *HybridStore) GetSiteAccountNativeQuota(ctx context.Context, accountID int64) (*model.SiteAccountNativeQuota, error) {
	return h.mysql.GetSiteAccountNativeQuota(ctx, accountID)
}

func (h *HybridStore) ClaimSiteCheckin(ctx context.Context, a *model.CheckinAttempt, taskID string) (*model.CheckinAttempt, error) {
	return h.mysql.ClaimSiteCheckin(ctx, a, taskID)
}
func (h *HybridStore) BeginSiteCheckin(ctx context.Context, run *model.CheckinRun, a *model.CheckinAttempt, taskID string) (*model.CheckinRun, *model.CheckinAttempt, error) {
	return h.mysql.BeginSiteCheckin(ctx, run, a, taskID)
}
func (h *HybridStore) MarkSiteCheckinSent(ctx context.Context, id int64, no int, taskID string, now int64) (bool, error) {
	return h.mysql.MarkSiteCheckinSent(ctx, id, no, taskID, now)
}
func (h *HybridStore) RecoverSiteCheckins(ctx context.Context, now int64) error {
	return h.mysql.RecoverSiteCheckins(ctx, now)
}
func (h *HybridStore) ClaimSiteCheckinRecovery(ctx context.Context, attemptID int64, attemptNo int, siteAccountID int64, localDay, source string, now int64) (*model.SiteCheckinRecoveryClaim, error) {
	return h.mysql.ClaimSiteCheckinRecovery(ctx, attemptID, attemptNo, siteAccountID, localDay, source, now)
}
func (h *HybridStore) ListUnreplayedSiteCheckinDecisions(ctx context.Context) ([]model.SiteCheckinRecoveryReplay, error) {
	return h.mysql.ListUnreplayedSiteCheckinDecisions(ctx)
}

func (h *HybridStore) GetCheckinAttempt(ctx context.Context, id int64) (*model.CheckinAttempt, error) {
	return h.mysql.GetCheckinAttempt(ctx, id)
}
