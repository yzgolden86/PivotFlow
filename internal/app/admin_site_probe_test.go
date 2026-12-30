package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yzgolden86/PivotFlow/internal/model"
	"github.com/yzgolden86/PivotFlow/internal/site/provider"
)

func TestHandleSiteProbeDistinguishesUnsupportedPlatformFromUnreachableSite(t *testing.T) {
	accessible := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/status" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"success":true,"data":{}}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer accessible.Close()

	unreachable := httptest.NewServer(http.NotFoundHandler())
	unreachableURL := unreachable.URL
	unreachable.Close()

	srv := newInMemoryServer(t)
	clients := provider.ClientFactory{AllowPrivate: true}
	srv.siteControl.probeClients = clients
	srv.siteControl.registry = provider.NewRegistry(provider.NewNewAPI(clients))

	accessibleSite := createProbeTestSite(t, srv, "accessible", accessible.URL)
	accessibleRecorder := runSiteProbe(t, srv, accessibleSite.ID)
	if accessibleRecorder.Code != http.StatusOK {
		t.Fatalf("accessible site probe status=%d body=%s", accessibleRecorder.Code, accessibleRecorder.Body.String())
	}
	updatedAccessible, err := srv.siteControl.store.GetSite(context.Background(), accessibleSite.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedAccessible.LastProbeStatus != "unsupported" || updatedAccessible.LastError != "" {
		t.Fatalf("accessible but unmatched site status=%q error=%q", updatedAccessible.LastProbeStatus, updatedAccessible.LastError)
	}

	unreachableSite := createProbeTestSite(t, srv, "unreachable", unreachableURL)
	unreachableRecorder := runSiteProbe(t, srv, unreachableSite.ID)
	if unreachableRecorder.Code != http.StatusBadGateway || !strings.Contains(unreachableRecorder.Body.String(), provider.CodeSiteUnreachable) {
		t.Fatalf("unreachable site status=%d body=%s", unreachableRecorder.Code, unreachableRecorder.Body.String())
	}
	updatedUnreachable, err := srv.siteControl.store.GetSite(context.Background(), unreachableSite.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedUnreachable.LastProbeStatus != "failed" || updatedUnreachable.LastError != provider.CodeSiteUnreachable {
		t.Fatalf("unreachable site status=%q error=%q", updatedUnreachable.LastProbeStatus, updatedUnreachable.LastError)
	}
}

func createProbeTestSite(t *testing.T, srv *Server, name, baseURL string) *model.Site {
	t.Helper()
	site, err := srv.siteControl.store.CreateSite(context.Background(), &model.Site{
		Name: name, BaseURL: baseURL, Platform: model.SitePlatformUnknown, Enabled: true,
		Timezone: "Asia/Shanghai", TagsJSON: "[]", LastProbeStatus: "unknown",
	})
	if err != nil {
		t.Fatal(err)
	}
	return site
}

func runSiteProbe(t *testing.T, srv *Server, siteID int64) *httptest.ResponseRecorder {
	t.Helper()
	c, recorder := newTestContext(t, newRequest(http.MethodPost, "/admin/sites/probe", nil))
	c.Params = gin.Params{{Key: "id", Value: fmt.Sprint(siteID)}}
	srv.siteControl.handleSiteProbe(c)
	return recorder
}
