package sql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/yzgolden86/PivotFlow/internal/model"
)

// ErrChannelCostConflict reports that a stable event ID was reused with a
// different cost payload.
var ErrChannelCostConflict = errors.New("channel cost event id conflict")

// ApplyChannelCostEvent records one immutable daily cost fact. SQLite is the
// authoritative local budget store; identical replays are no-ops and modified
// replays fail closed instead of silently changing a day's charge.
func (s *SQLStore) ApplyChannelCostEvent(ctx context.Context, event model.ChannelCostEvent) error {
	if err := event.Validate(); err != nil {
		return err
	}

	return s.WithTransaction(ctx, func(tx *sql.Tx) error {
		insert := `
			INSERT INTO channel_cost_events (
				id, identity_key, channel_id, day_bucket, currency, amount_usd,
				request_id, attempt_number, payload_hash, occurred_at_ms
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO NOTHING
		`
		if s.IsMySQL() {
			insert = `
				INSERT IGNORE INTO channel_cost_events (
					id, identity_key, channel_id, day_bucket, currency, amount_usd,
					request_id, attempt_number, payload_hash, occurred_at_ms
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			`
		} else if s.IsPostgres() {
			insert = `
				INSERT INTO channel_cost_events (
					id, identity_key, channel_id, day_bucket, currency, amount_usd,
					request_id, attempt_number, payload_hash, occurred_at_ms
				) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
				ON CONFLICT(id) DO NOTHING
			`
		}
		result, err := s.execTx(ctx, tx, insert,
			event.ID,
			event.ID,
			event.ChannelID,
			event.DayBucket,
			event.Currency,
			event.AmountUSD,
			event.RequestID,
			event.AttemptNumber,
			event.PayloadHash,
			event.OccurredAt.UTC().UnixMilli(),
		)
		if err != nil {
			return fmt.Errorf("insert channel cost event: %w", err)
		}
		rows, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("read channel cost event result: %w", err)
		}
		if rows != 0 {
			return nil
		}

		query := `
			SELECT payload_hash, channel_id, day_bucket, currency, amount_usd,
				request_id, attempt_number, occurred_at_ms
			FROM channel_cost_events
			WHERE id = ?
		`
		if !s.IsSQLite() {
			query += " FOR UPDATE"
		}
		var storedHash, dayBucket, currency, requestID string
		var storedChannelID int64
		var storedAmount float64
		var storedAttempt int
		var occurredAtMs int64
		if err := s.queryRowTx(ctx, tx, query, event.ID).Scan(
			&storedHash,
			&storedChannelID,
			&dayBucket,
			&currency,
			&storedAmount,
			&requestID,
			&storedAttempt,
			&occurredAtMs,
		); err != nil {
			return fmt.Errorf("inspect existing channel cost event: %w", err)
		}
		if storedHash != event.PayloadHash ||
			storedChannelID != event.ChannelID ||
			dayBucket != event.DayBucket ||
			currency != event.Currency ||
			storedAmount != event.AmountUSD ||
			requestID != event.RequestID ||
			storedAttempt != event.AttemptNumber ||
			occurredAtMs != event.OccurredAt.UTC().UnixMilli() {
			return fmt.Errorf("%w: id=%s", ErrChannelCostConflict, event.ID)
		}
		return nil
	})
}

// GetChannelCostsForDay sums only the exact day bucket, never log rows.
func (s *SQLStore) GetChannelCostsForDay(ctx context.Context, dayBucket string) (map[int64]float64, error) {
	if dayBucket == "" {
		return nil, errors.New("day bucket is required")
	}
	query := `
		SELECT channel_id, SUM(amount_usd)
		FROM channel_cost_events
		WHERE day_bucket = ?
		GROUP BY channel_id
	`
	if s.IsPostgres() {
		query = `
			SELECT channel_id, SUM(amount_usd)
			FROM channel_cost_events
			WHERE day_bucket = $1
			GROUP BY channel_id
		`
	}
	rows, err := s.QueryContext(ctx, query, dayBucket)
	if err != nil {
		return nil, fmt.Errorf("query channel costs for day: %w", err)
	}
	defer func() { _ = rows.Close() }()

	costs := make(map[int64]float64)
	for rows.Next() {
		var channelID int64
		var amount float64
		if err := rows.Scan(&channelID, &amount); err != nil {
			return nil, fmt.Errorf("scan channel cost: %w", err)
		}
		costs[channelID] = amount
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate channel costs: %w", err)
	}
	return costs, nil
}
