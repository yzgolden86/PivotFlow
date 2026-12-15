package app

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

func TestL01ProviderFailureRetainsObservedModelsAndManualIntent(t *testing.T) {
	for _, failAll := range []bool{false, true} {
		name := "partial_failure"
		if failAll {
			name = "total_failure"
		}
		t.Run(name, func(t *testing.T) {
			adapter := siteSyncPreviewAdapter([]provider.RoutingKeySnapshot{
				{ID: "ready", Name: "Ready", Key: "synthetic-ready-key", Enabled: true},
				{ID: "blocked", Name: "Blocked", Key: "synthetic-blocked-key", Enabled: true},
			}, map[string][]string{
				"synthetic-ready-key":   {"observed-ready-model"},
				"synthetic-blocked-key": {"observed-blocked-model"},
			})
			server, _, account := newSiteSyncPreviewFixture(t, adapter)
			ctx := context.Background()
			initial := newSiteTask("model_refresh", account.SiteID, account.ID, 2)
			server.siteControl.refreshAccount(ctx, initial, account.ID, true)
			if initial.Status != model.SiteTaskStatusSuccess {
				t.Fatalf("initial model discovery failed: %+v", initial)
			}
			before, err := server.store.ListSiteAccountModels(ctx, model.SiteModelFilter{SiteAccountID: account.ID})
			if err != nil || len(before) != 2 {
				t.Fatalf("initial model facts=%+v err=%v", before, err)
			}
			bindings, err := server.store.ListSiteChannelBindings(ctx)
			if err != nil || len(bindings) != 2 {
				t.Fatalf("initial projections=%+v err=%v", bindings, err)
			}
			var blockedChannelID int64
			for _, binding := range bindings {
				if binding.ProjectionKey == "key:blocked" {
					blockedChannelID = binding.ChannelID
				}
			}
			if blockedChannelID == 0 {
				t.Fatal("fixture did not create the blocked key's channel")
			}
			blockedChannel, err := server.store.GetConfig(ctx, blockedChannelID)
			if err != nil {
				t.Fatal(err)
			}
			blockedChannel.Enabled = false
			if _, err := server.store.UpdateConfig(ctx, blockedChannelID, blockedChannel); err != nil {
				t.Fatal(err)
			}
			if err := server.store.MarkSiteProjectionManual(ctx, blockedChannelID); err != nil {
				t.Fatal(err)
			}
			account.Enabled = false
			if _, err := server.store.UpdateSiteAccount(ctx, account.ID, account); err != nil {
				t.Fatal(err)
			}
			adapter.modelsByKey["synthetic-ready-key"] = []string{"observed-ready-new-model"}
			adapter.errorsByKey["synthetic-blocked-key"] = &provider.Error{Code: provider.CodeExpired, Message: "private-upstream-detail"}
			if failAll {
				adapter.errorsByKey["synthetic-ready-key"] = &provider.Error{Code: provider.CodeRequestFailed, Message: "private-upstream-detail"}
			}
			refresh := newSiteTask("model_refresh", account.SiteID, account.ID, 2)
			server.siteControl.refreshAccount(ctx, refresh, account.ID, true)
			wantStatus := model.SiteTaskStatusPartial
			if failAll {
				wantStatus = model.SiteTaskStatusFailed
			}
			if refresh.Status != wantStatus {
				t.Fatalf("failure task lost classification: %+v", refresh)
			}
			publicTask, err := json.Marshal(server.siteControl.siteTaskPayload(ctx, refresh))
			if err != nil || strings.Contains(string(publicTask), "private-upstream-detail") || !strings.Contains(string(publicTask), provider.CodeRequestFailed) {
				t.Fatalf("public task projection lost classification or leaked response detail: %s err=%v", publicTask, err)
			}
			after, err := server.store.ListSiteAccountModels(ctx, model.SiteModelFilter{SiteAccountID: account.ID})
			if err != nil {
				t.Fatal(err)
			}
			byModel := make(map[string]model.SiteAccountModel, len(after))
			for _, fact := range after {
				byModel[fact.Model] = fact
			}
			for _, old := range before {
				fact, retained := byModel[old.Model]
				if !retained || !fact.Stale || fact.LastSeenAt != old.LastSeenAt || fact.Source != old.Source || fact.CreatedAt != old.CreatedAt {
					t.Fatalf("failed discovery erased or refreshed historical evidence: before=%+v after=%+v retained=%v", old, fact, retained)
				}
			}
			current, newObserved := byModel["observed-ready-new-model"]
			if failAll {
				if newObserved || len(after) != 2 {
					t.Fatalf("total failure fabricated a new model fact: %+v", after)
				}
			} else if !newObserved || current.Stale || current.Source != "routing_key_models" || len(after) != 3 {
				t.Fatalf("partial failure discarded the successful key's new fact: %+v", after)
			}
			keptChannel, err := server.store.GetConfig(ctx, blockedChannelID)
			if err != nil || keptChannel.Enabled || !slices.Equal(keptChannel.GetModels(), []string{"observed-blocked-model"}) {
				t.Fatalf("failure changed a manually disabled projection: channel=%+v err=%v", keptChannel, err)
			}
			persisted, err := server.store.GetSiteAccount(ctx, account.ID)
			if err != nil || persisted.Enabled || persisted.LastRefreshStatus != wantStatus {
				t.Fatalf("failure changed manual activation or lost task status: account=%+v err=%v", persisted, err)
			}
		})
	}
}

func TestL01ProviderFailurePreservesGeneratedRoutingSupply(t *testing.T) {
	for _, failAll := range []bool{false, true} {
		name := "partial_failure"
		if failAll {
			name = "total_failure"
		}
		t.Run(name, func(t *testing.T) {
			adapter := siteSyncPreviewAdapter([]provider.RoutingKeySnapshot{
				{ID: "ready", Name: "Ready", Key: "synthetic-ready-key", Enabled: true},
				{ID: "blocked", Name: "Blocked", Key: "synthetic-blocked-key", Enabled: true},
			}, map[string][]string{
				"synthetic-ready-key":   {"ready-before-failure"},
				"synthetic-blocked-key": {"blocked-before-failure"},
			})
			server, _, account := newSiteSyncPreviewFixture(t, adapter)
			ctx := context.Background()
			initial := newSiteTask("model_refresh", account.SiteID, account.ID, 2)
			server.siteControl.refreshAccount(ctx, initial, account.ID, true)
			if initial.Status != model.SiteTaskStatusSuccess {
				t.Fatalf("initial generated supply failed: %+v", initial)
			}
			bindings, err := server.store.ListSiteChannelBindings(ctx)
			if err != nil || len(bindings) != 2 {
				t.Fatalf("initial generated bindings=%+v err=%v", bindings, err)
			}
			channelsByProjection := make(map[string]int64, len(bindings))
			for _, binding := range bindings {
				channel, err := server.store.GetConfig(ctx, binding.ChannelID)
				if err != nil || !channel.Enabled || binding.Ownership != "projected" || binding.Status != "active" {
					t.Fatalf("fixture requires active generated supply: binding=%+v channel=%+v err=%v", binding, channel, err)
				}
				channelsByProjection[binding.ProjectionKey] = binding.ChannelID
			}
			adapter.modelsByKey["synthetic-ready-key"] = []string{"ready-after-partial-failure"}
			adapter.errorsByKey["synthetic-blocked-key"] = &provider.Error{Code: provider.CodeRequestFailed, Message: "synthetic model read failure"}
			if failAll {
				adapter.errorsByKey["synthetic-ready-key"] = &provider.Error{Code: provider.CodeRequestFailed, Message: "synthetic model read failure"}
			}
			refresh := newSiteTask("model_refresh", account.SiteID, account.ID, 2)
			server.siteControl.refreshAccount(ctx, refresh, account.ID, true)
			wantStatus := model.SiteTaskStatusPartial
			if failAll {
				wantStatus = model.SiteTaskStatusFailed
			}
			if refresh.Status != wantStatus {
				t.Fatalf("failure task status=%s want=%s", refresh.Status, wantStatus)
			}
			after, err := server.store.ListSiteChannelBindings(ctx)
			if err != nil || len(after) != 2 {
				t.Fatalf("failed discovery removed generated bindings: bindings=%+v err=%v", after, err)
			}
			for _, binding := range after {
				if binding.ChannelID != channelsByProjection[binding.ProjectionKey] || binding.Ownership != "projected" || binding.Status != "active" {
					t.Fatalf("failed discovery replaced or deactivated generated supply: %+v", binding)
				}
				channel, err := server.store.GetConfig(ctx, binding.ChannelID)
				if err != nil || !channel.Enabled {
					t.Fatalf("failed discovery disabled generated channel: channel=%+v err=%v", channel, err)
				}
				wantModel := "blocked-before-failure"
				if binding.ProjectionKey == "key:ready" {
					wantModel = "ready-after-partial-failure"
					if failAll {
						wantModel = "ready-before-failure"
					}
				}
				if !slices.Equal(channel.GetModels(), []string{wantModel}) {
					t.Fatalf("generated channel models=%v want=%s", channel.GetModels(), wantModel)
				}
			}
		})
	}
}
