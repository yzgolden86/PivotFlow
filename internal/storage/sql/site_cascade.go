package sql

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// ClearSiteAccountSuspendMark drops the cascade mark for one account.
// Called only from the account PATCH path: an explicit toggle by the user must
// survive the next site enable/disable cycle.
func (s *SQLStore) ClearSiteAccountSuspendMark(ctx context.Context, accountID int64) error {
	if _, err := s.ExecContext(ctx, `
		UPDATE site_accounts SET suspended_by_site = 0 WHERE id = ?
	`, accountID); err != nil {
		return fmt.Errorf("clear site account suspend mark: %w", err)
	}
	return nil
}

// CascadeSiteSuspend stops or restores everything a site owns.
//
// Disabling: every still-enabled account of the site, and every projected
// channel bound to those accounts, is marked suspended_by_site and turned off.
// Rows already disabled are left alone and stay unmarked, so a manual stop is
// distinguishable from a cascade stop.
//
// Enabling: rows carrying the mark are restored unless their generated supply
// became inactive, and the mark is cleared. Anything the user disabled by hand
// before the cascade stays off.
//
// Both directions run in one transaction: a half-applied cascade would leave
// channels routing traffic to a site the user believes is off.
func (s *SQLStore) CascadeSiteSuspend(ctx context.Context, siteID int64, enable bool) (int, int, error) {
	nowMillis := siteNow()
	nowUnix := timeToUnix(time.Now())

	// Channels are reached through site_channel_bindings; the channels table has
	// no site_id. Only projected channels are touched — a manually created
	// channel that happens to point at the same upstream is not owned by the
	// site and must not be flipped underneath the user.
	var channelSQL, accountSQL string
	if enable {
		channelSQL = `
			UPDATE channels
			SET enabled = CASE WHEN id IN (
				SELECT channel_id FROM site_channel_bindings
				WHERE ownership = 'projected' AND status = 'inactive'
			) THEN 0 ELSE 1 END, suspended_by_site = 0, updated_at = ?, config_revision = config_revision + 1
			WHERE suspended_by_site = 1
			  AND id IN (
			    SELECT b.channel_id FROM site_channel_bindings b
			    JOIN site_accounts a ON a.id = b.site_account_id
			    WHERE a.site_id = ? AND b.channel_id IS NOT NULL
			  )`
		accountSQL = `
			UPDATE site_accounts
			SET enabled = 1, suspended_by_site = 0, updated_at = ?
			WHERE site_id = ? AND suspended_by_site = 1`
	} else {
		channelSQL = `
			UPDATE channels
			SET enabled = 0, suspended_by_site = 1, updated_at = ?, config_revision = config_revision + 1
			WHERE enabled = 1
			  AND id IN (
			    SELECT b.channel_id FROM site_channel_bindings b
			    JOIN site_accounts a ON a.id = b.site_account_id
			    WHERE a.site_id = ? AND b.channel_id IS NOT NULL
			  )`
		accountSQL = `
			UPDATE site_accounts
			SET enabled = 0, suspended_by_site = 1, updated_at = ?
			WHERE site_id = ? AND enabled = 1`
	}

	var channelRows, accountRows int64
	if err := s.withTx(ctx, func(tx *sql.Tx) error {
		if enable {
			// Preserve older inactive projections' enabled intent before the
			// channel update consumes their remaining cascade flags. Explicit
			// channel toggles clear that flag and are excluded from this transfer.
			if _, err := tx.ExecContext(ctx, s.q(`
				UPDATE site_channel_bindings
				SET last_sync_error = CASE last_sync_error
					WHEN 'upstream_empty_keep_disabled' THEN 'upstream_empty_restore_enabled'
					WHEN 'upstream_empty_restore_enabled' THEN 'upstream_empty_restore_enabled'
					ELSE 'upstream_removed_restore_enabled' END,
					updated_at = ?
				WHERE ownership = 'projected' AND status = 'inactive'
				  AND channel_id IN (SELECT id FROM channels WHERE suspended_by_site = 1)
				  AND site_account_id IN (SELECT id FROM site_accounts WHERE site_id = ?)
				`), nowMillis, siteID); err != nil {
				return fmt.Errorf("preserve inactive projection intent: %w", err)
			}
		}
		// Channels first: while disabling, this stops traffic before the
		// accounts that own them disappear from the enabled set.
		channelResult, err := tx.ExecContext(ctx, s.q(channelSQL), nowUnix, siteID)
		if err != nil {
			return fmt.Errorf("cascade channels: %w", err)
		}
		channelRows, _ = channelResult.RowsAffected()

		accountResult, err := tx.ExecContext(ctx, s.q(accountSQL), nowMillis, siteID)
		if err != nil {
			return fmt.Errorf("cascade accounts: %w", err)
		}
		accountRows, _ = accountResult.RowsAffected()
		return nil
	}); err != nil {
		return 0, 0, err
	}
	return int(accountRows), int(channelRows), nil
}
