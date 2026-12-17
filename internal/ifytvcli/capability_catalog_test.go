package ifytvcli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const catalogPathFixture = "/api/v1/cli/capabilities"

func TestCapabilityCatalogSearchKeepsSearchParametersAndApproval(t *testing.T) {
	wantQuery := url.Values{
		"kind": {"model"}, "q": {"双人 & voice"}, "accepts": {"image/png"},
		"produces": {"video/mp4"}, "cursor": {"next/+=="}, "limit": {"10"},
	}
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != catalogPathFixture ||
			r.Header.Get("Authorization") != "Bearer "+deviceToken || !reflect.DeepEqual(r.URL.Query(), wantQuery) {
			t.Errorf("unexpected catalog request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		jsonReply(w, 200, `{"items":[{"id":"model/video","kind":"model","title":"视频模型","input_types":["image/png"],"output_types":["video/mp4"],"available":true,"billing_hint":{"unit":"seconds"}}],"catalog_version":"2026-11","next_cursor":"next/+=="}`)
	})
	page, problem := c.searchCapabilityCatalog(context.Background(), options{authorizationID: productionTestConsent}, capabilityCatalogOptions{
		kind: "model", query: "双人 & voice", accepts: "image/png", produces: "video/mp4", cursor: "next/+==", limit: 10,
	})
	if problem != nil || page == nil {
		t.Fatalf("expected catalog page, got %+v (%v)", page, problem)
	}
	if len(page.Items) != 1 || page.Items[0].ID != "model/video" || page.NextCursor != "next/+==" ||
		string(page.CatalogVersion) != `"2026-11"` || page.Items[0].Available == nil || !*page.Items[0].Available {
		t.Fatalf("unexpected catalog page: %+v", page)
	}
}

func TestCapabilityCatalogKeepsDiagnosticsWhenNoModelsAreAvailable(t *testing.T) {
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, `{"items":[],"catalog_version":"v1","diagnostics":{"image":"image_authorization_required"}}`)
	})
	result, problem := c.execute(context.Background(), options{command: "capabilities search", authorizationID: productionTestConsent, catalog: capabilityCatalogOptions{kind: "model", produces: "image"}})
	if problem != nil {
		t.Fatal(problem)
	}
	for _, mode := range []struct {
		json bool
		want string
	}{
		{true, `"diagnostics":{"image":"image_authorization_required"}`},
		{false, "Image catalog diagnostic: image_authorization_required"},
	} {
		var stdout, stderr bytes.Buffer
		if err := render(&stdout, &stderr, result, mode.json); err != nil || !strings.Contains(stdout.String(), mode.want) {
			t.Fatalf("json=%v, want %q, got %q (%v)", mode.json, mode.want, stdout.String(), err)
		}
	}
}

func TestCapabilityCatalogDetailKeepsOpaqueIDAndSchemas(t *testing.T) {
	const id = "provider/video+中国"
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.EscapedPath() != catalogPathFixture+"/model/"+url.PathEscape(id) ||
			r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+deviceToken {
			t.Errorf("unexpected detail request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		jsonReply(w, 200, `{"id":"provider/video+中国","kind":"model","input_schema":{"type":"object"},"output_schema":true,"limits":{"duration":{"max":12}},"features":{"audio_reference":true},"schema_version":2}`)
	})
	detail, problem := c.readCapabilityCatalog(context.Background(), options{authorizationID: productionTestConsent}, capabilityCatalogOptions{kind: "model", id: id})
	if problem != nil || detail == nil {
		t.Fatalf("expected typed capability detail, got %+v (%v)", detail, problem)
	}
	if detail.ID != id || detail.Kind != "model" || string(detail.SchemaVersion) != "2" ||
		string(detail.InputSchema) != `{"type":"object"}` || string(detail.OutputSchema) != "true" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
}

func TestCapabilityCatalogDetailKeepsBillingHint(t *testing.T) {
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, `{"id":"account-image","kind":"model","available":true,"input_schema":{},"output_schema":{},"limits":{},"features":{},"schema_version":1,"billing_hint":{"estimate_kind":"unknown","image_reason":"image_budget_unverifiable"}}`)
	})
	result, problem := c.execute(context.Background(), options{command: "capabilities get", authorizationID: productionTestConsent, catalog: capabilityCatalogOptions{kind: "model", id: "account-image"}})
	if problem != nil {
		t.Fatal(problem)
	}
	var stdout, stderr bytes.Buffer
	if err := render(&stdout, &stderr, result, true); err != nil || !strings.Contains(stdout.String(), `"image_reason":"image_budget_unverifiable"`) {
		t.Fatalf("expected the image budget reason, got %q (%v)", stdout.String(), err)
	}
}

func TestCapabilityCatalogRejectsInvalidSearchBeforeSending(t *testing.T) {
	var hits atomic.Int32
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) { hits.Add(1) })
	for _, p := range []capabilityCatalogOptions{
		{kind: "script"}, {limit: 101}, {limit: -1}, {query: " "}, {query: "name\r\n"},
		{accepts: "image png"}, {cursor: "page\x00"}, {kind: "model", id: "provider/model"},
	} {
		page, problem := c.searchCapabilityCatalog(context.Background(), options{authorizationID: productionTestConsent}, p)
		if page != nil || problem == nil || problem.Code != "usage" {
			t.Errorf("expected a usage failure for %+v, got %+v (%v)", p, page, problem)
		}
	}
	for _, p := range []capabilityCatalogOptions{{}, {id: "some"}, {kind: "model", id: "."},
		{kind: "model", id: ".."}, {kind: "model", id: "a\\b"}, {kind: "model", id: "a", limit: 10}} {
		detail, problem := c.readCapabilityCatalog(context.Background(), options{authorizationID: productionTestConsent}, p)
		if detail != nil || problem == nil || problem.Code != "usage" {
			t.Errorf("expected a detail usage failure for %+v, got %+v (%v)", p, detail, problem)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("invalid requests reached the service: %d", hits.Load())
	}
}

func TestCapabilityCatalogRejectsInconsistentReplies(t *testing.T) {
	const goodItem = `{"id":"example","kind":"model","title":"Demo","input_types":[],"output_types":[],"available":false}`
	const pageStart = `{"catalog_version":"v1","items":[`
	for _, tc := range []struct {
		name, reply string
		detail      bool
	}{
		{name: "unknown kind in reply", reply: pageStart + `{"id":"example","kind":"script","title":"Demo","input_types":[],"output_types":[],"available":true}]}`},
		{name: "duplicate catalog entries", reply: pageStart + goodItem + "," + goodItem + `]}`},
		{name: "missing availability", reply: pageStart + `{"id":"example","kind":"model","title":"Demo","input_types":[],"output_types":[]}]}`},
		{name: "missing catalog version", reply: `{"items":[]}`},
		{name: "different model", detail: true, reply: `{"id":"other","kind":"model","input_schema":{},"output_schema":{},"limits":{},"features":{},"schema_version":"v1"}`},
		{name: "schema must be a schema object or boolean", detail: true, reply: `{"id":"example","kind":"model","input_schema":"object","output_schema":{},"limits":{},"features":{},"schema_version":"v1"}`},
		{name: "limits required", detail: true, reply: `{"id":"example","kind":"model","input_schema":{},"output_schema":{},"features":{},"schema_version":"v1"}`},
		{name: "wrong type returned", detail: true, reply: `{"id":"example","kind":"voice","input_schema":{},"output_schema":{},"limits":{},"features":{},"schema_version":"v1"}`},
		{name: "unmatched search kind", reply: pageStart + `{"id":"example","kind":"voice","title":"Demo","input_types":[],"output_types":[],"available":true}]}`},
		{name: "invalid version", detail: true, reply: `{"id":"example","kind":"model","input_schema":{},"output_schema":{},"limits":{},"features":{},"schema_version":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) { jsonReply(w, 200, tc.reply) })
			o := options{authorizationID: productionTestConsent}
			p := capabilityCatalogOptions{kind: "model"}
			if tc.detail {
				p.id = "example"
				if detail, problem := c.readCapabilityCatalog(context.Background(), o, p); detail != nil || problem == nil || problem.Code != "invalid_response" {
					t.Fatalf("expected invalid detail, got %+v (%v)", detail, problem)
				}
				return
			}
			if page, problem := c.searchCapabilityCatalog(context.Background(), o, p); page != nil || problem == nil || problem.Code != "invalid_response" {
				t.Fatalf("expected invalid page, got %+v (%v)", page, problem)
			}
		})
	}
}

func TestCapabilityCatalogRequiresPinnedDeviceAndRejectsCrossOrigin(t *testing.T) {
	var hits, redirected atomic.Int32
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirected.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer foreign.Close()
	c := productionTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, foreign.URL, http.StatusTemporaryRedirect)
	})
	if page, problem := c.searchCapabilityCatalog(context.Background(), options{}, capabilityCatalogOptions{}); page != nil || problem == nil || problem.Code != "device_login_required" {
		t.Fatalf("expected a sign-in error, got %+v (%v)", page, problem)
	}
	approval := options{authorizationID: productionTestConsent}
	if page, problem := c.searchCapabilityCatalog(context.Background(), approval, capabilityCatalogOptions{}); page != nil || problem == nil || problem.Code != "redirect_rejected" {
		t.Fatalf("expected to reject cross-origin catalog, got %+v (%v)", page, problem)
	}
	if hits.Load() != 1 || redirected.Load() != 0 {
		t.Fatalf("unexpected catalog network behavior: %d site hits and %d redirected hits", hits.Load(), redirected.Load())
	}
}
