package sql

import (
	"context"
	"database/sql"
	"errors"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

func (s *SQLStore) GetSiteAccountNativeQuota(ctx context.Context, accountID int64) (*model.SiteAccountNativeQuota, error) {
	var quantity sql.NullInt64
	var fact model.SiteNativeQuota
	var record model.SiteAccountNativeQuota
	err := s.QueryRowContext(ctx, `SELECT quantity,unit,source,protocol,observed_at,checked_at FROM site_account_native_quotas WHERE site_account_id=?`, accountID).
		Scan(&quantity, &fact.Unit, &fact.Source, &fact.Protocol, &record.ObservedAt, &record.CheckedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if record.CheckedAt <= 0 || record.ObservedAt < 0 || record.ObservedAt > record.CheckedAt {
		return nil, errors.New("invalid native quota observation times")
	}
	if quantity.Valid {
		fact.Quantity = quantity.Int64
		if err := fact.Validate(); err != nil {
			return nil, err
		}
		if record.ObservedAt == 0 {
			return nil, errors.New("native quota observation time missing")
		}
		record.Fact = &fact
	} else if record.ObservedAt != 0 || fact.Unit != "" || fact.Source != "" || fact.Protocol != "" {
		return nil, errors.New("incomplete native quota observation")
	}
	return &record, nil
}

func (s *SQLStore) applySiteNativeQuota(ctx context.Context, tx *sql.Tx, event model.SiteOutcome) error {
	insert := `INSERT INTO site_account_native_quotas(site_account_id,checked_at) VALUES(?,?) ON CONFLICT(site_account_id) DO NOTHING`
	if s.IsMySQL() {
		insert = `INSERT INTO site_account_native_quotas(site_account_id,checked_at) VALUES(?,?) ON DUPLICATE KEY UPDATE site_account_id=site_account_id`
	}
	if _, err := s.execTx(ctx, tx, insert, event.SiteAccountID, event.OccurredAt); err != nil {
		return err
	}
	if _, err := s.execTx(ctx, tx, `UPDATE site_account_native_quotas SET checked_at=? WHERE site_account_id=? AND checked_at<?`, event.OccurredAt, event.SiteAccountID, event.OccurredAt); err != nil {
		return err
	}
	if fact := event.NativeQuota; fact != nil {
		_, err := s.execTx(ctx, tx, `UPDATE site_account_native_quotas SET quantity=?,unit=?,source=?,protocol=?,observed_at=? WHERE site_account_id=? AND observed_at<?`, fact.Quantity, fact.Unit, fact.Source, fact.Protocol, event.OccurredAt, event.SiteAccountID, event.OccurredAt)
		return err
	}
	return nil
}
