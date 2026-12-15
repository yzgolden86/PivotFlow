package sql

import (
	"context"
	"database/sql"
	"errors"
)

type HybridChannelState struct {
	Generation         int64
	Deleted            bool
	LastConfigRevision uint64
}

func (s *SQLStore) LoadHybridChannelState(ctx context.Context, channelID int64) (HybridChannelState, error) {
	var state HybridChannelState
	var deleted int
	err := s.QueryRowContext(ctx, `SELECT generation,deleted,last_config_revision FROM hybrid_channel_tombstones WHERE channel_id=?`, channelID).Scan(&state.Generation, &deleted, &state.LastConfigRevision)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	state.Deleted = deleted != 0
	return state, err
}

func (s *SQLStore) restoreChannelIdentityTx(ctx context.Context, tx *sql.Tx, channelID int64) error {
	if _, err := s.execTx(ctx, tx, `UPDATE channels SET config_revision=CASE WHEN config_revision<=(SELECT last_config_revision FROM hybrid_channel_tombstones WHERE channel_id=?) THEN (SELECT last_config_revision+1 FROM hybrid_channel_tombstones WHERE channel_id=?) ELSE config_revision END WHERE id=?`, channelID, channelID, channelID); err != nil {
		return err
	}
	_, err := s.execTx(ctx, tx, `UPDATE hybrid_channel_tombstones SET deleted=0 WHERE channel_id=?`, channelID)
	return err
}

func (s *SQLStore) SyncHybridChannelState(ctx context.Context, channelID int64, state HybridChannelState, revision uint64) error {
	if channelID <= 0 || state.Generation < 0 || (!state.Deleted && revision == 0) {
		return errors.New("invalid mirrored channel identity")
	}
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		view := s.newTransactionView(tx)
		previous, err := view.LoadHybridChannelState(ctx, channelID)
		if err != nil {
			return err
		}
		if previous.Generation != state.Generation {
			if _, err := s.execTx(ctx, tx, `DELETE FROM debug_logs WHERE log_id IN (SELECT id FROM logs WHERE channel_id=?)`, channelID); err != nil {
				return err
			}
			if _, err := s.execTx(ctx, tx, `DELETE FROM logs WHERE channel_id=?`, channelID); err != nil {
				return err
			}
		}
		query := `INSERT INTO hybrid_channel_tombstones(channel_id,generation,deleted,last_config_revision) VALUES(?,?,?,?) ON CONFLICT(channel_id) DO UPDATE SET generation=excluded.generation,deleted=excluded.deleted,last_config_revision=excluded.last_config_revision`
		if s.IsMySQL() {
			query = `INSERT INTO hybrid_channel_tombstones(channel_id,generation,deleted,last_config_revision) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE generation=VALUES(generation),deleted=VALUES(deleted),last_config_revision=VALUES(last_config_revision)`
		}
		if _, err := s.execTx(ctx, tx, query, channelID, state.Generation, state.Deleted, state.LastConfigRevision); err != nil {
			return err
		}
		if !state.Deleted {
			_, err = s.execTx(ctx, tx, `UPDATE channels SET config_revision=? WHERE id=?`, revision, channelID)
		}
		return err
	})
	if err == nil {
		s.setChannelDeleted(channelID, state.Deleted)
	}
	return err
}
