package app

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/yzgolden86/PivotFlow/internal/model"

	"github.com/gin-gonic/gin"
)

func TestL07InlineChannelPriorityHandlerReturnsRecoverableConflict(t *testing.T) {
	server, store, cleanup := setupAdminTestServer(t)
	defer cleanup()
	ctx := context.Background()
	created, err := store.CreateConfig(ctx, &model.Config{
		Name:           "l07-inline-handler",
		URLs:           model.ChannelURLs{{URL: "https://priority.example.com"}},
		ModelEntries:   []model.ModelEntry{{Model: "model-a"}},
		Priority:       5,
		Enabled:        true,
		AuthType:       model.AuthTypeAPIKey,
		CostMultiplier: 1,
	})
	if err != nil {
		t.Fatalf("CreateConfig: %v", err)
	}

	requestBody := map[string]any{"priority": 30, "expected_revision": created.Revision}
	channelID := strconv.FormatInt(created.ID, 10)
	requestContext, recorder := newTestContext(t, newJSONRequest(t, http.MethodPatch, "/admin/channels/"+channelID+"/priority", requestBody))
	requestContext.Params = gin.Params{{Key: "id", Value: channelID}}
	server.HandleChannelPriority(requestContext)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	updated := mustParseAPIResponse[struct {
		Priority int    `json:"priority"`
		Revision uint64 `json:"revision"`
	}](t, recorder.Body.Bytes()).Data
	if updated.Priority != 30 || updated.Revision <= created.Revision {
		t.Fatalf("updated=%+v, want priority 30 and newer revision", updated)
	}

	requestContext, recorder = newTestContext(t, newJSONRequest(t, http.MethodPatch, "/admin/channels/"+channelID+"/priority", requestBody))
	requestContext.Params = gin.Params{{Key: "id", Value: channelID}}
	server.HandleChannelPriority(requestContext)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("stale status=%d, want 409 body=%s", recorder.Code, recorder.Body.String())
	}
	var conflict channelConfigConflictData
	mustUnmarshalAPIResponseData(t, recorder.Body.Bytes(), &conflict)
	if conflict.CurrentRevision != updated.Revision {
		t.Fatalf("conflict revision=%d, want %d", conflict.CurrentRevision, updated.Revision)
	}
	if len(conflict.ChangedFields) != 1 || conflict.ChangedFields[0] != "routing" {
		t.Fatalf("conflict changed_fields=%v, want routing", conflict.ChangedFields)
	}
	if strings.Contains(recorder.Body.String(), "priority.example.com") {
		t.Fatalf("conflict response leaked channel URL: %s", recorder.Body.String())
	}
	after, err := store.GetConfig(ctx, created.ID)
	if err != nil {
		t.Fatalf("GetConfig after conflict: %v", err)
	}
	if after.Priority != 30 || after.Revision != updated.Revision {
		t.Fatalf("stale inline save overwrote channel: priority=%d revision=%d", after.Priority, after.Revision)
	}
}

func TestL07InlineChannelPriorityHandlerRejectsMissingRevision(t *testing.T) {
	server, _, cleanup := setupAdminTestServer(t)
	defer cleanup()
	requestContext, recorder := newTestContext(t, newJSONRequest(t, http.MethodPatch, "/admin/channels/1/priority", map[string]any{"priority": 10}))
	requestContext.Params = gin.Params{{Key: "id", Value: "1"}}
	server.HandleChannelPriority(requestContext)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d, want 400 body=%s", recorder.Code, recorder.Body.String())
	}
}
