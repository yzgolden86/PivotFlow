package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yzgolden86/PivotFlow/internal/model"

	"github.com/gin-gonic/gin"
)

func TestL07RequestTraceExportUsesStableScopeAndRedacts(t *testing.T) {
	first := sensitiveRequestTraceForAPI()
	second := *first
	second.RequestID = "pf_req_fedcba9876543210fedcba9876543210"
	store := &requestTraceAPIStore{traces: []*model.RequestTrace{first, &second}}
	server := &Server{store: store}
	context, recorder := newTestContext(t, newRequest(
		http.MethodGet,
		"/admin/request-traces/export?range=this_week&search=needle&outcome=success&upstream_failures=1&auth_token_id="+"42",
		nil,
	))
	context.Set(webIdentityContextKey, WebIdentity{Role: model.WebRoleAdmin})

	server.HandleRequestTraceExport(context)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if disposition := recorder.Header().Get("Content-Disposition"); !strings.Contains(disposition, "attachment;") || !strings.Contains(disposition, ".json") {
		t.Fatalf("Content-Disposition=%q, want JSON attachment", disposition)
	}
	response := mustParseAPIResponse[requestTraceExport](t, recorder.Body.Bytes())
	document := response.Data
	if document.Version != requestTraceExportVersion || document.Total != 2 || document.Exported != 2 || !document.Complete || document.Truncated {
		t.Fatalf("unexpected export metadata: %+v", document)
	}
	if document.Range != "this_week" || document.Filters.Outcome != "success" || !document.Filters.UpstreamFailuresOnly || !document.Filters.SearchApplied {
		t.Fatalf("unexpected export filters: %+v range=%q", document.Filters, document.Range)
	}
	if len(document.Rows) != 2 {
		t.Fatalf("rows=%d, want 2", len(document.Rows))
	}
	if document.Rows[0].ActualModel != "private-upstream-model" || document.Rows[0].ChannelName != "private-channel-name" {
		t.Fatalf("admin export omitted permitted routing labels: %+v", document.Rows[0])
	}

	store.mu.Lock()
	filter := cloneRequestTraceAPIFilter(store.listFilter)
	since, until, limit, offset := store.listSince, store.listUntil, store.listLimit, store.listOffset
	store.mu.Unlock()
	if filter == nil || filter.AuthTokenID == nil || *filter.AuthTokenID != 42 || filter.Search != "needle" {
		t.Fatalf("export filter=%+v, want explicit admin filters", filter)
	}
	if limit != requestTraceExportMaxRows+1 || offset != 0 {
		t.Fatalf("export limit/offset=%d/%d, want %d/0", limit, offset, requestTraceExportMaxRows+1)
	}
	if document.RangeStartedAt != since.UnixMilli() || document.RangeEndedAt != until.UnixMilli() {
		t.Fatalf("export range=%d/%d, query range=%d/%d", document.RangeStartedAt, document.RangeEndedAt, since.UnixMilli(), until.UnixMilli())
	}

	body := recorder.Body.String()
	for _, forbidden := range []string{
		"needle",
		"private-origin.example.com",
		`"auth_token_id"`,
		`"key_index"`,
		`"url_index"`,
		`"endpoint"`,
		`"attempt_summaries"`,
	} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("export leaked forbidden field/value %q: %s", forbidden, body)
		}
	}
}

func TestL07RequestTraceExportForcesTokenOwnershipAndHidesRouting(t *testing.T) {
	trace := sensitiveRequestTraceForAPI()
	store := &requestTraceAPIStore{traces: []*model.RequestTrace{trace}}
	server := &Server{store: store}
	context, recorder := newTestContext(t, newRequest(
		http.MethodGet,
		"/dashboard/request-traces/export?range=today&auth_token_id=999",
		nil,
	))
	setRequestTraceAPITokenIdentity(context, 42)

	server.HandleRequestTraceExport(context)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	response := mustParseAPIResponse[requestTraceExport](t, recorder.Body.Bytes())
	if len(response.Data.Rows) != 1 {
		t.Fatalf("rows=%d, want 1", len(response.Data.Rows))
	}
	row := response.Data.Rows[0]
	if row.ActualModel != "" || row.ChannelID != 0 || row.ChannelName != "" {
		t.Fatalf("token export leaked routing identity: %+v", row)
	}
	store.mu.Lock()
	filter := cloneRequestTraceAPIFilter(store.listFilter)
	store.mu.Unlock()
	if filter == nil || filter.AuthTokenID == nil || *filter.AuthTokenID != 42 {
		t.Fatalf("token export filter=%+v, want forced token ID 42", filter)
	}
	body := recorder.Body.String()
	for _, secret := range []string{"private-channel-name", "private-upstream-model", "private-origin.example.com"} {
		if strings.Contains(body, secret) {
			t.Fatalf("token export leaked %q: %s", secret, body)
		}
	}
}

func TestL07RequestTraceExportMarksRowAndByteTruncation(t *testing.T) {
	trace := sensitiveRequestTraceForAPI()
	second := *trace
	second.RequestID = "pf_req_11111111111111111111111111111111"
	third := *trace
	third.RequestID = "pf_req_22222222222222222222222222222222"
	params := &PaginationParams{Range: "today"}
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local)

	rowLimited := buildRequestTraceExport(
		[]*model.RequestTrace{trace, &second, &third},
		3,
		params,
		&model.RequestTraceFilter{},
		true,
		now,
		2,
		2*1024*1024,
	)
	if rowLimited.Exported != 2 || !rowLimited.Truncated || rowLimited.Complete {
		t.Fatalf("row-limited export=%+v, want 2/3 truncated", rowLimited)
	}

	long := sensitiveRequestTraceForAPI()
	long.Model = strings.Repeat("m", 191)
	long.ChannelName = strings.Repeat("c", 191)
	byteLimited := buildRequestTraceExport(
		[]*model.RequestTrace{long},
		1,
		params,
		&model.RequestTraceFilter{},
		true,
		now,
		10,
		900,
	)
	if !byteLimited.Truncated || byteLimited.Complete || byteLimited.Exported >= 1 {
		t.Fatalf("byte-limited export=%+v, want zero exported and truncation", byteLimited)
	}
	encoded, err := json.Marshal(byteLimited)
	if err != nil {
		t.Fatalf("marshal byte-limited export: %v", err)
	}
	if len(encoded) > 900 {
		t.Fatalf("byte-limited export size=%d, want <= 900", len(encoded))
	}
}

func TestL07RequestTraceExportUsesFetchedExtraRowForCompleteness(t *testing.T) {
	trace := sensitiveRequestTraceForAPI()
	second := *trace
	second.RequestID = "pf_req_33333333333333333333333333333333"
	document := buildRequestTraceExport(
		[]*model.RequestTrace{trace, &second},
		1,
		&PaginationParams{Range: "today"},
		&model.RequestTraceFilter{},
		true,
		time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local),
		1,
		2*1024*1024,
	)
	if document.Total != 2 {
		t.Fatalf("total=%d, want fetched count 2", document.Total)
	}
	if document.Exported != 1 || document.Complete || !document.Truncated {
		t.Fatalf("extra fetched row was reported as complete: %+v", document)
	}
}

func TestL07RequestTraceExportLabelsInvalidCustomRangeAsToday(t *testing.T) {
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local)
	document := buildRequestTraceExport(
		nil,
		0,
		&PaginationParams{Range: "custom"},
		&model.RequestTraceFilter{},
		true,
		now,
		10,
		2*1024*1024,
	)
	if document.Range != "today" || document.Filters.Range != "today" {
		t.Fatalf("invalid custom range=%q filters=%q, want today/today", document.Range, document.Filters.Range)
	}
}

func TestL07RequestTraceExportRoutePrecedesDetailParameter(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := &Server{store: &requestTraceAPIStore{}}
	router := gin.New()
	registerRequestTraceRoutes(router.Group("/admin"), server)
	registerRequestTraceRoutes(router.Group("/dashboard"), server)
	for _, path := range []string{
		"/admin/request-traces/export?range=today",
		"/dashboard/request-traces/export?range=today",
	} {
		context, recorder := newTestContext(t, newRequest(http.MethodGet, path, nil))
		router.ServeHTTP(recorder, context.Request)
		if recorder.Code != http.StatusOK {
			t.Fatalf("static export route %q resolved to detail handler: status=%d body=%s", path, recorder.Code, recorder.Body.String())
		}
	}
}
