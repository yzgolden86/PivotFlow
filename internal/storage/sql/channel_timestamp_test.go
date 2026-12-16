package sql_test

import (
	"context"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"
	sqlstore "github.com/yzgolden86/PivotFlow/internal/storage/sql"
)

func assertUnixSecondsNearNow(t *testing.T, label string, value, now int64) {
	t.Helper()
	if value < now-60 || value > now+60 {
		t.Fatalf("%s=%d is not a current Unix seconds timestamp (now=%d)", label, value, now)
	}
}

func assertChannelTimestampsUseSeconds(t *testing.T, ctx context.Context, store *sqlstore.SQLStore, channelID int64) {
	t.Helper()
	var createdAt, updatedAt int64
	if err := store.QueryRowContext(ctx, "SELECT created_at, updated_at FROM channels WHERE id=?", channelID).Scan(&createdAt, &updatedAt); err != nil {
		t.Fatalf("read channel %d timestamps: %v", channelID, err)
	}
	now := time.Now().Unix()
	assertUnixSecondsNearNow(t, "channels.created_at", createdAt, now)
	assertUnixSecondsNearNow(t, "channels.updated_at", updatedAt, now)
}

func assertProjectedAPIKeyTimestampsUseSeconds(t *testing.T, ctx context.Context, store *sqlstore.SQLStore, channelID int64) {
	t.Helper()
	rows, err := store.QueryContext(ctx, "SELECT created_at, updated_at FROM api_keys WHERE channel_id=?", channelID)
	if err != nil {
		t.Fatalf("read api_keys timestamps for channel %d: %v", channelID, err)
	}
	defer func() { _ = rows.Close() }()
	now := time.Now().Unix()
	count := 0
	for rows.Next() {
		var createdAt, updatedAt int64
		if err := rows.Scan(&createdAt, &updatedAt); err != nil {
			t.Fatalf("scan api_keys timestamps: %v", err)
		}
		assertUnixSecondsNearNow(t, "api_keys.created_at", createdAt, now)
		assertUnixSecondsNearNow(t, "api_keys.updated_at", updatedAt, now)
		count++
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate api_keys timestamps: %v", err)
	}
	if count == 0 {
		t.Fatalf("channel %d has no projected api_keys", channelID)
	}
}

func TestSiteProjectionChannelTimestampsUseSeconds(t *testing.T) {
	store := newTestStore(t, "projection-channel-timestamps.db")
	ss := store.(*sqlstore.SQLStore)
	ctx := context.Background()
	site := restoreTestCreateSite(t, ctx, store, "projection-timestamps")
	account := restoreTestCreateAccount(t, ctx, store, site.ID, "account")
	input := model.SiteProjectionInput{
		SiteAccountID: account.ID,
		ProjectionKey: "key:timestamps",
		BaseURL:       "https://upstream.example",
		Protocols:     []string{"openai"},
		Models:        []string{"gpt-4"},
		APIKey:        "sk-timestamp-projection",
		Enabled:       true,
		Force:         true,
	}

	first, err := store.UpsertSiteProjection(ctx, input)
	if err != nil {
		t.Fatalf("create projection: %v", err)
	}
	assertChannelTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)
	assertProjectedAPIKeyTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)

	input.Models = []string{"gpt-4", "gpt-4o"}
	if _, err := store.UpsertSiteProjection(ctx, input); err != nil {
		t.Fatalf("update projection: %v", err)
	}
	assertChannelTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)

	account.Enabled = false
	account.Status = model.SiteAccountStatusDisabled
	if _, err := store.UpdateSiteAccount(ctx, account.ID, account); err != nil {
		t.Fatalf("disable site account: %v", err)
	}
	assertChannelTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)

	account.Enabled = true
	account.Status = model.SiteAccountStatusHealthy
	if _, err := store.UpdateSiteAccount(ctx, account.ID, account); err != nil {
		t.Fatalf("enable site account: %v", err)
	}
	empty := input
	empty.Models = nil
	if _, err := store.UpsertSiteProjection(ctx, empty); err != nil {
		t.Fatalf("empty projection: %v", err)
	}
	assertChannelTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)

	if _, err := store.UpsertSiteProjection(ctx, input); err != nil {
		t.Fatalf("recover projection: %v", err)
	}
	assertChannelTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)
	assertProjectedAPIKeyTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)

	if err := store.DeactivateSiteProjectionsExcept(ctx, account.ID, nil); err != nil {
		t.Fatalf("deactivate projections: %v", err)
	}
	assertChannelTimestampsUseSeconds(t, ctx, ss, first.Channel.ID)
}

func TestSiteOutcomeRefreshExpiredChannelTimestampUsesSeconds(t *testing.T) {
	store := newTestStore(t, "outcome-channel-timestamps.db")
	ss := store.(*sqlstore.SQLStore)
	ctx := context.Background()
	site := restoreTestCreateSite(t, ctx, store, "outcome-timestamps")
	account := restoreTestCreateAccount(t, ctx, store, site.ID, "account")
	projection, err := store.UpsertSiteProjection(ctx, model.SiteProjectionInput{
		SiteAccountID: account.ID,
		ProjectionKey: "key:outcome-timestamps",
		BaseURL:       "https://upstream.example",
		Protocols:     []string{"openai"},
		Models:        []string{"gpt-4"},
		APIKey:        "sk-outcome-timestamp-projection",
		Enabled:       true,
		Force:         true,
	})
	if err != nil {
		t.Fatalf("create projection: %v", err)
	}
	occurredAt := time.Now().Add(-2 * time.Minute).UnixMilli()
	outcome := model.SiteOutcome{
		ID:            "refresh-expired-channel-timestamp",
		Kind:          "refresh",
		SiteID:        site.ID,
		SiteAccountID: account.ID,
		OccurredAt:    occurredAt,
		LocalDay:      time.Now().Format("2006-01-02"),
		Refresh:       &model.SiteOutcomeRefresh{Status: "success", AccountStatus: model.SiteAccountStatusExpired},
	}
	if err := store.ApplySiteOutcome(ctx, outcome); err != nil {
		t.Fatalf("apply refresh outcome: %v", err)
	}
	var updatedAt int64
	if err := ss.QueryRowContext(ctx, "SELECT updated_at FROM channels WHERE id=?", projection.Channel.ID).Scan(&updatedAt); err != nil {
		t.Fatalf("read channel updated_at: %v", err)
	}
	if updatedAt != occurredAt/1000 {
		t.Fatalf("channels.updated_at=%d, want Unix seconds %d", updatedAt, occurredAt/1000)
	}
}

func TestConfigMetadataParsesLegacyMillisecondTimestamps(t *testing.T) {
	store := newTestStore(t, "legacy-millisecond-timestamps.db")
	ss := store.(*sqlstore.SQLStore)
	ctx := context.Background()
	channelID := createTestChannel(t, ctx, store, "legacy-millisecond-channel")
	createTestAPIKey(t, ctx, store, channelID, 0)

	const createdMs = int64(1700000000123)
	const updatedMs = int64(1700000123456)
	if _, err := ss.ExecContext(ctx, "UPDATE channels SET created_at=?, updated_at=? WHERE id=?", createdMs, updatedMs, channelID); err != nil {
		t.Fatalf("write legacy channel timestamps: %v", err)
	}
	if _, err := ss.ExecContext(ctx, "UPDATE api_keys SET created_at=?, updated_at=? WHERE channel_id=?", createdMs, updatedMs, channelID); err != nil {
		t.Fatalf("write legacy api_key timestamps: %v", err)
	}

	configs, err := store.ListConfigMetadata(ctx)
	if err != nil {
		t.Fatalf("list config metadata: %v", err)
	}
	var found *model.Config
	for _, cfg := range configs {
		if cfg.ID == channelID {
			found = cfg
			break
		}
	}
	if found == nil {
		t.Fatalf("channel %d missing from metadata list", channelID)
	}
	if got, want := found.CreatedAt.Unix(), createdMs/1000; got != want {
		t.Fatalf("channel created_at unix=%d, want %d", got, want)
	}
	if got, want := found.UpdatedAt.Unix(), updatedMs/1000; got != want {
		t.Fatalf("channel updated_at unix=%d, want %d", got, want)
	}

	keys, err := store.GetAPIKeys(ctx, channelID)
	if err != nil {
		t.Fatalf("get api keys: %v", err)
	}
	if len(keys) != 1 {
		t.Fatalf("api key count=%d, want 1", len(keys))
	}
	if got, want := keys[0].CreatedAt.Unix(), createdMs/1000; got != want {
		t.Fatalf("api key created_at unix=%d, want %d", got, want)
	}
	if got, want := keys[0].UpdatedAt.Unix(), updatedMs/1000; got != want {
		t.Fatalf("api key updated_at unix=%d, want %d", got, want)
	}
}
