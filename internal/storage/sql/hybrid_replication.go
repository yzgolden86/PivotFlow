package sql

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/util"
)

type hybridHistoryLog struct {
	Entry             model.LogEntry      `json:"entry"`
	TimeMS            int64               `json:"time_ms"`
	CostDetailJSON    string              `json:"cost_detail"`
	KeyHealth         *model.APIKeyHealth `json:"key_health,omitempty"`
	ChannelGeneration int64               `json:"channel_generation,omitempty"`
}

type hybridHistoryPayload struct {
	Logs   []hybridHistoryLog    `json:"logs,omitempty"`
	Traces []*model.RequestTrace `json:"traces,omitempty"`
}

func newHybridHistoryEvent(lane string, at int64, count int, payload hybridHistoryPayload) (*model.HybridHistoryEvent, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(data)
	return &model.HybridHistoryEvent{
		ID: hex.EncodeToString(nonce[:]), Lane: lane, OccurredAt: at,
		RecordCount: count, Payload: string(data), PayloadSHA256: hex.EncodeToString(digest[:]),
	}, nil
}

func (s *SQLStore) AppendHybridLogs(ctx context.Context, entries []*model.LogEntry) (*model.HybridHistoryEvent, error) {
	entries = s.filterDeletedChannelLogs(entries)
	if len(entries) == 0 {
		return nil, nil
	}
	payload := hybridHistoryPayload{Logs: make([]hybridHistoryLog, 0, len(entries))}
	credentials := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.APIKeyUsed != "" {
			credentials = append(credentials, entry.APIKeyUsed)
		}
	}
	redact := hybridCredentialRedactor(credentials)
	for _, entry := range entries {
		if entry.Time.IsZero() {
			entry.Time = model.JSONTime{Time: time.Now()}
		}
		clone := *entry
		clone.DebugData = nil
		clone.Message = redact(clone.Message)
		clone.APIKeyHash = util.HashAPIKey(entry.APIKeyUsed)
		if clone.APIKeyUsed != "" {
			clone.APIKeyUsed = util.MaskAPIKey(clone.APIKeyUsed)
		}
		at := entry.Time.UnixMilli()
		record := hybridHistoryLog{Entry: clone, TimeMS: at, CostDetailJSON: entry.CostDetailJSON}
		if health, ok := model.ObserveAPIKeyHealth(entry); ok {
			record.KeyHealth = &health
		}
		payload.Logs = append(payload.Logs, record)
	}
	var event *model.HybridHistoryEvent
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		event = nil
		liveEntries := make([]*model.LogEntry, 0, len(entries))
		livePayload := hybridHistoryPayload{Logs: make([]hybridHistoryLog, 0, len(entries))}
		for index, entry := range entries {
			generation, deleted, err := s.hybridChannelGenerationTx(ctx, tx, entry.ChannelID)
			if err != nil {
				return err
			}
			if deleted {
				continue
			}
			record := payload.Logs[index]
			record.ChannelGeneration = generation
			liveEntries = append(liveEntries, entry)
			livePayload.Logs = append(livePayload.Logs, record)
		}
		if len(liveEntries) == 0 {
			return nil
		}
		oldest := livePayload.Logs[0].TimeMS
		for _, record := range livePayload.Logs {
			oldest = min(oldest, record.TimeMS)
		}
		var err error
		event, err = newHybridHistoryEvent("logs", oldest, len(liveEntries), livePayload)
		if err != nil {
			return err
		}
		view := s.newTransactionView(tx)
		if err := view.BatchAddLogs(ctx, liveEntries); err != nil {
			return err
		}
		return view.insertHybridHistoryEvent(ctx, event)
	})
	return event, err
}

func (s *SQLStore) AppendHybridRequestTraces(ctx context.Context, traces []*model.RequestTrace) (*model.HybridHistoryEvent, error) {
	if len(traces) == 0 {
		return nil, nil
	}
	var oldest int64
	for _, trace := range traces {
		if oldest == 0 || trace.StartedAt < oldest {
			oldest = trace.StartedAt
		}
	}
	event, err := newHybridHistoryEvent("request_traces", oldest, len(traces), hybridHistoryPayload{Traces: traces})
	if err != nil {
		return nil, err
	}
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		view := s.newTransactionView(tx)
		if err := view.BatchAddRequestTraces(ctx, traces); err != nil {
			return err
		}
		return view.insertHybridHistoryEvent(ctx, event)
	})
	return event, err
}

func (s *SQLStore) insertHybridHistoryEvent(ctx context.Context, event *model.HybridHistoryEvent) error {
	if _, err := s.ExecContext(ctx, `INSERT INTO hybrid_replication_outbox(event_id,lane,occurred_at,record_count,payload_json,payload_sha256) VALUES(?,?,?,?,?,?)`, event.ID, event.Lane, event.OccurredAt, event.RecordCount, event.Payload, event.PayloadSHA256); err != nil {
		return err
	}
	return s.QueryRowContext(ctx, `SELECT id FROM hybrid_replication_outbox WHERE event_id=?`, event.ID).Scan(&event.Sequence)
}

func (s *SQLStore) PendingHybridHistory(ctx context.Context, limit int) ([]*model.HybridHistoryEvent, error) {
	limit = min(max(limit, 1), 100)
	rows, err := s.QueryContext(ctx, `SELECT id,event_id,lane,occurred_at,record_count,payload_json,payload_sha256 FROM hybrid_replication_outbox WHERE acknowledged=0 ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	events := make([]*model.HybridHistoryEvent, 0)
	for rows.Next() {
		event := &model.HybridHistoryEvent{}
		if err := rows.Scan(&event.Sequence, &event.ID, &event.Lane, &event.OccurredAt, &event.RecordCount, &event.Payload, &event.PayloadSHA256); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *SQLStore) LoadHybridHistoryState(ctx context.Context) (model.HybridHistoryState, error) {
	state := model.HybridHistoryState{}
	if err := s.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(record_count),0),COALESCE(MIN(occurred_at),0) FROM hybrid_replication_outbox WHERE acknowledged=0`).Scan(&state.Pending, &state.Records, &state.OldestAt); err != nil {
		return state, err
	}
	err := s.QueryRowContext(ctx, `SELECT lane,position,occurred_at FROM hybrid_replication_cursors ORDER BY position DESC LIMIT 1`).Scan(&state.Cursor.Lane, &state.Cursor.Position, &state.Cursor.OccurredAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return state, err
}

func (s *SQLStore) AcknowledgeHybridHistory(ctx context.Context, event *model.HybridHistoryEvent) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := s.execTx(ctx, tx, `UPDATE hybrid_replication_outbox SET acknowledged=1,payload_json='' WHERE event_id=? AND payload_sha256=?`, event.ID, event.PayloadSHA256); err != nil {
			return err
		}
		var firstPending sql.NullInt64
		if err := s.queryRowTx(ctx, tx, `SELECT MIN(id) FROM hybrid_replication_outbox WHERE lane=? AND acknowledged=0`, event.Lane).Scan(&firstPending); err != nil {
			return err
		}
		query := `SELECT id,occurred_at FROM hybrid_replication_outbox WHERE lane=? AND acknowledged=1`
		args := []any{event.Lane}
		if firstPending.Valid {
			query += " AND id<?"
			args = append(args, firstPending.Int64)
		}
		query += " ORDER BY id DESC LIMIT 1"
		var position, occurredAt int64
		err := s.queryRowTx(ctx, tx, query, args...).Scan(&position, &occurredAt)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		upsert := `INSERT INTO hybrid_replication_cursors(lane,position,occurred_at) VALUES(?,?,?) ON CONFLICT(lane) DO UPDATE SET position=excluded.position,occurred_at=excluded.occurred_at WHERE hybrid_replication_cursors.position<excluded.position`
		if s.IsMySQL() {
			upsert = `INSERT INTO hybrid_replication_cursors(lane,position,occurred_at) VALUES(?,?,?) ON DUPLICATE KEY UPDATE occurred_at=IF(position<VALUES(position),VALUES(occurred_at),occurred_at),position=GREATEST(position,VALUES(position))`
		}
		if _, err := s.execTx(ctx, tx, upsert, event.Lane, position, occurredAt); err != nil {
			return err
		}
		_, err = s.execTx(ctx, tx, `DELETE FROM hybrid_replication_outbox WHERE lane=? AND acknowledged=1 AND id<=?`, event.Lane, position)
		return err
	})
}

func (s *SQLStore) ApplyHybridHistory(ctx context.Context, event *model.HybridHistoryEvent) error {
	if event == nil || strings.TrimSpace(event.ID) == "" || event.RecordCount <= 0 {
		return errors.New("invalid hybrid history event identity or count")
	}
	digest := sha256.Sum256([]byte(event.Payload))
	if hex.EncodeToString(digest[:]) != event.PayloadSHA256 {
		return errors.New("hybrid history payload checksum mismatch")
	}
	var payload hybridHistoryPayload
	if err := json.Unmarshal([]byte(event.Payload), &payload); err != nil {
		return err
	}
	switch event.Lane {
	case "logs":
		if len(payload.Logs) != event.RecordCount || len(payload.Traces) != 0 {
			return errors.New("hybrid history logs payload does not match event")
		}
	case "request_traces":
		if len(payload.Traces) != event.RecordCount || len(payload.Logs) != 0 {
			return errors.New("hybrid history traces payload does not match event")
		}
		for _, trace := range payload.Traces {
			if trace == nil {
				return errors.New("hybrid history trace is missing")
			}
		}
	default:
		return errors.New("unsupported hybrid history lane")
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	claim := hex.EncodeToString(nonce[:])
	return s.withTx(ctx, func(tx *sql.Tx) error {
		insert := `INSERT INTO hybrid_replication_receipts(event_id,payload_sha256,claim_token,applied_at) VALUES(?,?,?,?) ON CONFLICT(event_id) DO NOTHING`
		if s.IsMySQL() {
			insert = `INSERT INTO hybrid_replication_receipts(event_id,payload_sha256,claim_token,applied_at) VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE event_id=event_id`
		}
		if _, err := s.execTx(ctx, tx, insert, event.ID, event.PayloadSHA256, claim, time.Now().UnixMilli()); err != nil {
			return err
		}
		query := `SELECT payload_sha256,claim_token FROM hybrid_replication_receipts WHERE event_id=?`
		if !s.IsSQLite() {
			query += " FOR UPDATE"
		}
		var storedHash, owner string
		if err := s.queryRowTx(ctx, tx, query, event.ID).Scan(&storedHash, &owner); err != nil {
			return err
		}
		if storedHash != event.PayloadSHA256 {
			return errors.New("hybrid history event identity conflict")
		}
		if owner != claim {
			return nil
		}
		if event.Lane == "request_traces" {
			return s.newTransactionView(tx).BatchAddRequestTraces(ctx, payload.Traces)
		}
		for _, record := range payload.Logs {
			entry := record.Entry
			generation, deleted, err := s.hybridChannelGenerationTx(ctx, tx, entry.ChannelID)
			if err != nil {
				return err
			}
			if record.ChannelGeneration > generation {
				return errors.New("hybrid history channel generation is ahead of primary configuration")
			}
			if deleted || record.ChannelGeneration < generation {
				continue
			}
			entry.Time = model.JSONTime{Time: time.UnixMilli(record.TimeMS)}
			entry.CostDetailJSON = record.CostDetailJSON
			args := logRowArgs(&entry)
			args[13] = entry.APIKeyHash
			if _, err := s.execTx(ctx, tx, logsInsertColumns+logRowPlaceholders, args...); err != nil {
				return fmt.Errorf("insert replicated log: %w", err)
			}
			if err := s.applyHybridKeyHealthTx(ctx, tx, record); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *SQLStore) hybridChannelGenerationTx(ctx context.Context, tx *sql.Tx, channelID int64) (int64, bool, error) {
	if !s.IsSQLite() {
		var existingID int64
		err := s.queryRowTx(ctx, tx, `SELECT id FROM channels WHERE id=? FOR UPDATE`, channelID).Scan(&existingID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, false, err
		}
	}
	query := `SELECT generation,deleted FROM hybrid_channel_tombstones WHERE channel_id=?`
	if !s.IsSQLite() {
		query += " FOR UPDATE"
	}
	var generation int64
	var deleted int
	err := s.queryRowTx(ctx, tx, query, channelID).Scan(&generation, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return generation, deleted != 0, err
}

func (s *SQLStore) applyHybridKeyHealthTx(ctx context.Context, tx *sql.Tx, record hybridHistoryLog) error {
	if record.KeyHealth == nil || record.Entry.APIKeyHash == "" {
		return nil
	}
	query := `SELECT id,api_key FROM api_keys WHERE channel_id=?`
	if !s.IsSQLite() {
		query += " FOR UPDATE"
	}
	rows, err := s.newTransactionView(tx).QueryContext(ctx, query, record.Entry.ChannelID)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var matchingIDs []int64
	for rows.Next() {
		var keyID int64
		var storedKey string
		if err := rows.Scan(&keyID, &storedKey); err != nil {
			return err
		}
		plaintext, err := s.openSecret(storedKey)
		if err != nil {
			return err
		}
		if util.HashAPIKey(plaintext) == record.Entry.APIKeyHash {
			matchingIDs = append(matchingIDs, keyID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	health := record.KeyHealth
	for _, keyID := range matchingIDs {
		if _, err := s.execTx(ctx, tx, `UPDATE api_keys SET health_status=?,health_reason=?,health_status_code=?,health_checked_at=? WHERE id=? AND health_checked_at<=?`, health.Status, health.Reason, health.StatusCode, health.CheckedAt, keyID, health.CheckedAt); err != nil {
			return err
		}
	}
	return nil
}

func hybridCredentialRedactor(credentials []string) func(string) string {
	patterns := make([]*regexp.Regexp, 0, len(credentials))
	seen := make(map[string]bool)
	for _, credential := range credentials {
		if seen[credential] {
			continue
		}
		seen[credential] = true
		var pattern strings.Builder
		for _, character := range credential {
			encoded, _ := json.Marshal(string(character))
			escaped := string(encoded[1 : len(encoded)-1])
			if character == '/' {
				escaped = `\/`
			}
			unicodeEscape := ""
			for _, unit := range utf16.Encode([]rune{character}) {
				unicodeEscape += fmt.Sprintf(`\u%04x`, unit)
			}
			pattern.WriteString("(?:" + regexp.QuoteMeta(string(character)) + "|" + regexp.QuoteMeta(escaped) + "|" + "(?i:" + regexp.QuoteMeta(unicodeEscape) + "))")
		}
		patterns = append(patterns, regexp.MustCompile(pattern.String()))
	}
	return func(message string) string {
		for _, pattern := range patterns {
			message = pattern.ReplaceAllString(message, "[REDACTED]")
		}
		return message
	}
}
