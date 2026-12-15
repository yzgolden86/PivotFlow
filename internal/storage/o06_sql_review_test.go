package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func o06ReviewOpen(t *testing.T, path string) *sqlstore.SQLStore {
	t.Helper()
	store, err := CreateSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store.(*sqlstore.SQLStore)
}

func o06ReviewConfig(t *testing.T, store *sqlstore.SQLStore, id int64) *model.Config {
	t.Helper()
	config, err := store.CreateConfig(context.Background(), &model.Config{
		ID: id, Name: fmt.Sprintf("review-%d", id), Enabled: true,
		URLs: model.ChannelURLs{{URL: "https://review.example"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func o06ReviewLog(channelID int64, status int, at time.Time, key string) *model.LogEntry {
	return &model.LogEntry{
		ChannelID: channelID, StatusCode: status, Time: model.JSONTime{Time: at},
		Model: "review-model", APIKeyUsed: key, Message: "upstream summary",
	}
}

func TestO06SQLReviewDeletedMixedBatchSurvivesRestart(t *testing.T) {
	for _, deletion := range []string{"channel", "site", "account"} {
		t.Run(deletion, func(t *testing.T) {
			ctx := context.Background()
			directory := t.TempDir()
			localPath, primaryPath := filepath.Join(directory, "local.db"), filepath.Join(directory, "primary.db")
			local, primary := o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
			var deletedID int64
			var siteID, accountID int64
			if deletion == "channel" {
				deletedID = o06ReviewConfig(t, primary, 71).ID
			} else {
				site, err := primary.CreateSite(ctx, &model.Site{Name: "review", Platform: model.SitePlatformNewAPIFamily, BaseURL: "https://review.example", Enabled: true, TagsJSON: "[]", Timezone: "UTC"})
				if err != nil {
					t.Fatal(err)
				}
				account, err := primary.CreateSiteAccount(ctx, &model.SiteAccount{SiteID: site.ID, Label: "review", CredentialType: model.CredentialTypeAccessToken, CredentialCiphertext: "synthetic", Enabled: true})
				if err != nil {
					t.Fatal(err)
				}
				projection, err := primary.UpsertSiteProjection(ctx, model.SiteProjectionInput{SiteAccountID: account.ID, ProjectionKey: "review", Name: "projected", BaseURL: site.BaseURL, Protocols: []string{"openai"}, Models: []string{"review-model"}, APIKey: "synthetic-review-key", Enabled: true})
				if err != nil {
					t.Fatal(err)
				}
				deletedID, siteID, accountID = projection.Channel.ID, site.ID, account.ID
			}
			o06ReviewConfig(t, local, deletedID)
			o06ReviewConfig(t, local, 72)
			o06ReviewConfig(t, primary, 72)
			base := time.Now().Add(-time.Minute)
			event, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(deletedID, 401, base, "synthetic-review-key"), o06ReviewLog(72, 200, base, "survivor-review-key")})
			if err != nil {
				t.Fatal(err)
			}
			if err := local.DeleteConfig(ctx, deletedID); err != nil {
				t.Fatal(err)
			}
			switch deletion {
			case "channel":
				err = primary.DeleteConfig(ctx, deletedID)
			case "site":
				err = primary.DeleteSite(ctx, siteID)
			case "account":
				err = primary.DeleteSiteAccount(ctx, accountID)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := local.Close(); err != nil {
				t.Fatal(err)
			}
			if err := primary.Close(); err != nil {
				t.Fatal(err)
			}
			local, primary = o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
			pending, err := local.PendingHybridHistory(ctx, 10)
			if err != nil || len(pending) != 1 || pending[0].PayloadSHA256 != event.PayloadSHA256 || pending[0].RecordCount != 2 {
				t.Fatalf("mixed original event lost: pending=%+v err=%v", pending, err)
			}
			for range 2 {
				if err := primary.ApplyHybridHistory(ctx, pending[0]); err != nil {
					t.Fatal(err)
				}
			}
			logs, err := primary.ListLogs(ctx, base.Add(-time.Minute), 10, 0, nil)
			if err != nil || len(logs) != 1 || logs[0].ChannelID != 72 {
				t.Errorf("deleted channel resurrected or survivor lost: logs=%+v err=%v", logs, err)
			}
			if err := local.AcknowledgeHybridHistory(ctx, pending[0]); err != nil {
				t.Fatal(err)
			}
			state, err := local.LoadHybridHistoryState(ctx)
			if err != nil || state.Pending != 0 || state.Cursor.Position != event.Sequence {
				t.Fatalf("original mixed event was not fully acknowledged: %+v err=%v", state, err)
			}
			o06ReviewConfig(t, local, deletedID)
			o06ReviewConfig(t, primary, deletedID)
			restored, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(deletedID, 200, base.Add(time.Second), "restored-key")})
			if err != nil || restored == nil {
				t.Fatalf("restore could not append: %v", err)
			}
			if err := primary.ApplyHybridHistory(ctx, restored); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := primary.QueryRowContext(ctx, "SELECT COUNT(*) FROM logs WHERE channel_id=?", deletedID).Scan(&count); err != nil || count != 1 {
				t.Fatalf("explicit restore did not clear deletion marker: count=%d err=%v", count, err)
			}
		})
	}
}

func TestO06SQLReviewHealthReplayOrderingIdentityAndSkip(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	localPath, primaryPath := filepath.Join(directory, "local.db"), filepath.Join(directory, "primary.db")
	local, primary := o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
	for _, store := range []*sqlstore.SQLStore{local, primary} {
		o06ReviewConfig(t, store, 81)
		if err := store.CreateAPIKeysBatch(ctx, []*model.APIKey{
			{ChannelID: 81, KeyIndex: 0, APIKey: "synthetic-health-key"},
			{ChannelID: 81, KeyIndex: 1, APIKey: "synthetic-replaced-key"},
			{ChannelID: 81, KeyIndex: 2, APIKey: "synthetic-skipped-key"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	failure := o06ReviewLog(81, 401, base, "synthetic-health-key")
	failure.Duration = 5
	success := o06ReviewLog(81, 200, base.Add(10*time.Second), "synthetic-health-key")
	success.Duration = 2
	skipped := o06ReviewLog(81, 401, base.Add(30*time.Second), "synthetic-skipped-key")
	skipped.SkipKeyHealth = true
	event, err := local.AppendHybridLogs(ctx, []*model.LogEntry{failure, success, skipped, o06ReviewLog(81, 401, base, "synthetic-replaced-key")})
	if err != nil {
		t.Fatal(err)
	}
	late, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(81, 401, base.Add(time.Second), "synthetic-health-key")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := primary.ExecContext(ctx, "UPDATE api_keys SET key_index=9 WHERE channel_id=81 AND key_index=0"); err != nil {
		t.Fatal(err)
	}
	if _, err := primary.ExecContext(ctx, "UPDATE api_keys SET api_key=? WHERE channel_id=81 AND key_index=1", "synthetic-new-key"); err != nil {
		t.Fatal(err)
	}
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	if err := primary.Close(); err != nil {
		t.Fatal(err)
	}
	local, primary = o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
	assertHealth := func(want string, checkedAt int64) {
		t.Helper()
		keys, err := primary.GetAPIKeys(ctx, 81)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range keys {
			if key.APIKey == "synthetic-health-key" {
				if key.Health.Status != want || key.Health.CheckedAt != checkedAt {
					t.Errorf("replay health=%+v, want status=%s at=%d", key.Health, want, checkedAt)
				}
			} else if key.Health.CheckedAt != 0 {
				t.Errorf("skip/replacement credential tainted: %+v", key.Health)
			}
		}
	}
	pending, err := local.PendingHybridHistory(ctx, 10)
	if err != nil || len(pending) != 2 {
		t.Fatalf("restart pending=%d err=%v", len(pending), err)
	}
	if err := primary.ApplyHybridHistory(ctx, pending[0]); err != nil {
		t.Fatal(err)
	}
	assertHealth("healthy", base.Add(12*time.Second).UnixMilli())
	if err := primary.ApplyHybridHistory(ctx, late); err != nil {
		t.Fatal(err)
	}
	assertHealth("healthy", base.Add(12*time.Second).UnixMilli())
	if _, err := primary.ExecContext(ctx, "UPDATE api_keys SET health_status='manual',health_checked_at=0 WHERE channel_id=81 AND key_index=9"); err != nil {
		t.Fatal(err)
	}
	if err := primary.ApplyHybridHistory(ctx, event); err != nil {
		t.Fatal(err)
	}
	assertHealth("manual", 0)
}

func TestO06SQLReviewPayloadRedactsCredentialEchoPreservesDebugBoundary(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	primary := o06ReviewOpen(t, filepath.Join(t.TempDir(), "primary.db"))
	key := "synthetic-secret-credential"
	escaped := `synthetic-\u0073ecret-credential`
	entry := o06ReviewLog(0, 401, time.Now(), key)
	entry.Message = `invalid_api_key upstream rejected ` + key + ` {"key":"` + escaped + `"}; request=req-review`
	entry.DebugData = &model.DebugLogEntry{ReqBody: []byte("private-request-body"), RespBody: []byte("private-response-body"), OriginalReqBody: []byte("private-original-body")}
	event, err := local.AppendHybridLogs(ctx, []*model.LogEntry{entry})
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Logs []struct {
			Entry model.LogEntry `json:"entry"`
		} `json:"logs"`
	}
	if err := json.Unmarshal([]byte(event.Payload), &payload); err != nil {
		t.Fatal(err)
	}
	message := payload.Logs[0].Entry.Message
	if strings.Contains(message, key) || strings.Contains(message, escaped) {
		t.Errorf("credential echo leaked through replication message: %s", message)
	}
	if !strings.Contains(message, "invalid_api_key") || !strings.Contains(message, "request=req-review") {
		t.Errorf("useful summary removed: %s", message)
	}
	for _, body := range []string{"private-request-body", "private-response-body", "private-original-body"} {
		if strings.Contains(event.Payload, body) {
			t.Errorf("debug body crossed replication boundary: %s", body)
		}
	}
	var body []byte
	if err := local.QueryRowContext(ctx, "SELECT req_body FROM debug_logs LIMIT 1").Scan(&body); err != nil || string(body) != "private-request-body" {
		t.Fatalf("local debug body changed: body=%q err=%v", body, err)
	}
	if err := primary.ApplyHybridHistory(ctx, event); err != nil {
		t.Fatal(err)
	}
	logs, err := primary.ListLogs(ctx, entry.Time.Add(-time.Minute), 10, 0, nil)
	if err != nil || len(logs) != 1 || logs[0].Message != message {
		t.Fatalf("sanitized remote summary lost: logs=%+v err=%v", logs, err)
	}
	var count int
	if err := primary.QueryRowContext(ctx, "SELECT COUNT(*) FROM debug_logs").Scan(&count); err != nil || count != 0 {
		t.Fatalf("debug data replicated: count=%d err=%v", count, err)
	}
	if entry.Message != `invalid_api_key upstream rejected `+key+` {"key":"`+escaped+`"}; request=req-review` {
		t.Fatal("replication mutated caller's diagnostic message")
	}
}

func TestO06SQLReviewRecreatedIDRejectsOldPendingGeneration(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	localPath, primaryPath := filepath.Join(directory, "local.db"), filepath.Join(directory, "primary.db")
	local, primary := o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
	for _, store := range []*sqlstore.SQLStore{local, primary} {
		o06ReviewConfig(t, store, 91)
	}
	base := time.Now().Add(-time.Minute)
	old, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(91, 401, base, "synthetic-old-generation")})
	if err != nil {
		t.Fatal(err)
	}
	for _, store := range []*sqlstore.SQLStore{local, primary} {
		if err := store.DeleteConfig(ctx, 91); err != nil {
			t.Fatal(err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	}
	local, primary = o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
	blocked, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(91, 200, base, "synthetic-deleted-generation")})
	if err != nil || blocked != nil {
		t.Errorf("restart forgot local persistent deletion: event=%+v err=%v", blocked, err)
	}
	for _, store := range []*sqlstore.SQLStore{local, primary} {
		o06ReviewConfig(t, store, 91)
	}
	if err := primary.ApplyHybridHistory(ctx, old); err != nil {
		t.Fatal(err)
	}
	fresh, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(91, 200, base.Add(time.Second), "synthetic-new-generation")})
	if err != nil || fresh == nil {
		t.Fatalf("recreated ID could not append new event: %v", err)
	}
	if err := local.Close(); err != nil {
		t.Fatal(err)
	}
	if err := primary.Close(); err != nil {
		t.Fatal(err)
	}
	local, primary = o06ReviewOpen(t, localPath), o06ReviewOpen(t, primaryPath)
	for _, event := range []*model.HybridHistoryEvent{old, fresh, old} {
		if err := primary.ApplyHybridHistory(ctx, event); err != nil {
			t.Fatal(err)
		}
		if err := local.AcknowledgeHybridHistory(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := primary.ListLogs(ctx, base.Add(-time.Minute), 10, 0, nil)
	if err != nil || len(logs) != 1 || logs[0].StatusCode != 200 {
		t.Fatalf("recreated channel resurrected old generation: logs=%+v err=%v", logs, err)
	}
}

func TestO06SQLReviewEscapedCredentialAcrossBatchMessages(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	key := `synthetic/quote"slash\credential`
	encoded, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	escaped := strings.ReplaceAll(string(encoded[1:len(encoded)-1]), "/", `\/`)
	entries := []*model.LogEntry{
		o06ReviewLog(0, 401, time.Now(), key),
		o06ReviewLog(0, 401, time.Now(), ""),
	}
	entries[1].Message = "useful-summary " + escaped
	event, err := local.AppendHybridLogs(ctx, entries)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Logs []struct {
			Entry model.LogEntry `json:"entry"`
		} `json:"logs"`
	}
	if err := json.Unmarshal([]byte(event.Payload), &payload); err != nil {
		t.Fatal(err)
	}
	if got := payload.Logs[1].Entry.Message; strings.Contains(got, escaped) || !strings.Contains(got, "useful-summary") {
		t.Fatalf("JSON escaped credential from another batch entry leaked: %s", got)
	}
}

func TestO06SQLReviewHealthAndReceiptRollbackTogether(t *testing.T) {
	ctx := context.Background()
	local := o06ReviewOpen(t, filepath.Join(t.TempDir(), "local.db"))
	primaryPath := filepath.Join(t.TempDir(), "primary.db")
	primary := o06ReviewOpen(t, primaryPath)
	o06ReviewConfig(t, primary, 101)
	if err := primary.CreateAPIKeysBatch(ctx, []*model.APIKey{{ChannelID: 101, KeyIndex: 0, APIKey: "synthetic-atomic-health-key"}}); err != nil {
		t.Fatal(err)
	}
	base := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	event, err := local.AppendHybridLogs(ctx, []*model.LogEntry{o06ReviewLog(101, 401, base, "synthetic-atomic-health-key")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := primary.ExecContext(ctx, `CREATE TRIGGER review_fail_health BEFORE UPDATE ON api_keys BEGIN SELECT RAISE(ABORT,'review health fault'); END`); err != nil {
		t.Fatal(err)
	}
	if err := primary.ApplyHybridHistory(ctx, event); err == nil {
		t.Fatal("health failure did not abort replicated transaction")
	}
	for _, table := range []string{"logs", "hybrid_replication_receipts"} {
		var count int
		if err := primary.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial commit in %s: count=%d err=%v", table, count, err)
		}
	}
	if _, err := primary.ExecContext(ctx, `DROP TRIGGER review_fail_health`); err != nil {
		t.Fatal(err)
	}
	if err := primary.ApplyHybridHistory(ctx, event); err != nil {
		t.Fatal(err)
	}
	key, err := primary.GetAPIKey(ctx, 101, 0)
	if err != nil || key.Health.Status != "invalid" || key.Health.CheckedAt != base.UnixMilli() {
		t.Fatalf("401 health was not committed after retry: key=%+v err=%v", key, err)
	}
	if err := primary.Close(); err != nil {
		t.Fatal(err)
	}
	primary = o06ReviewOpen(t, primaryPath)
	if _, err := primary.ExecContext(ctx, `CREATE TRIGGER review_no_duplicate_health BEFORE UPDATE ON api_keys BEGIN SELECT RAISE(ABORT,'duplicate health update'); END`); err != nil {
		t.Fatal(err)
	}
	if err := primary.ApplyHybridHistory(ctx, event); err != nil {
		t.Fatalf("persisted receipt repeated health after restart: %v", err)
	}
}

func TestO06SQLReviewDeleteAndRestoreRollbackPreserveGeneration(t *testing.T) {
	ctx := context.Background()
	store := o06ReviewOpen(t, filepath.Join(t.TempDir(), "store.db"))
	o06ReviewConfig(t, store, 111)
	rollback := errors.New("review outer rollback")
	if err := store.WithSerializableTransaction(ctx, func(ctx context.Context, view *sqlstore.SQLStore) error {
		if err := view.DeleteConfig(ctx, 111); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	var count int
	if err := store.QueryRowContext(ctx, "SELECT COUNT(*) FROM hybrid_channel_tombstones WHERE channel_id=111").Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled back deletion retained marker: count=%d err=%v", count, err)
	}
	if err := store.DeleteConfig(ctx, 111); err != nil {
		t.Fatal(err)
	}
	if err := store.WithSerializableTransaction(ctx, func(ctx context.Context, view *sqlstore.SQLStore) error {
		if _, err := view.CreateConfig(ctx, &model.Config{ID: 111, Name: "rollback-restore", URLs: model.ChannelURLs{{URL: "https://review.example"}}}); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	var generation int64
	var deleted int
	if err := store.QueryRowContext(ctx, "SELECT generation,deleted FROM hybrid_channel_tombstones WHERE channel_id=111").Scan(&generation, &deleted); err != nil || generation != 1 || deleted != 1 {
		t.Fatalf("rolled back restore changed marker: generation=%d deleted=%d err=%v", generation, deleted, err)
	}
	if err := store.DeleteConfig(ctx, 111); err != nil {
		t.Fatal(err)
	}
	if err := store.QueryRowContext(ctx, "SELECT generation FROM hybrid_channel_tombstones WHERE channel_id=111").Scan(&generation); err != nil || generation != 1 {
		t.Fatalf("repeated deletion advanced generation: generation=%d err=%v", generation, err)
	}
	o06ReviewConfig(t, store, 111)
	for range 2 {
		if err := store.DeleteConfig(ctx, 111); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.QueryRowContext(ctx, "SELECT generation FROM hybrid_channel_tombstones WHERE channel_id=111").Scan(&generation); err != nil || generation != 2 {
		t.Fatalf("recreated channel's next deletion was not idempotent: generation=%d err=%v", generation, err)
	}
}
