package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

func newMockServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/stats":
			_, _ = w.Write([]byte(`[{"title":"Operadores","count":152,"count_ocpi":59},{"title":"Emplazamientos","count":14636,"count_ocpi":14008}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/cpos":
			_, _ = w.Write([]byte(`{"data":[{"id":"cpo-1","name":"ACCIONA","source_type":"OCPI"}],"pagination":{"page":1,"per_page":20,"total_count":152,"total_pages":8}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/connector_types":
			_, _ = w.Write([]byte(`[{"code":"IEC_62196_T2_COMBO"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/locations":
			_, _ = w.Write([]byte(`{"data":[{"id":"loc-1","status":"AVAILABLE","name":"Estación Sol","owner":{"name":"Ionity"},"coordinates":{"latitude":"40.4170","longitude":"-3.7040"},"evses":[{"evse_id":"ES*ION*E1","status":"AVAILABLE","connectors":[{"id":"c1","standard":"IEC_62196_T2_COMBO","max_electric_power":150000}]}]}],"pagination":{"page":1,"per_page":20,"total_count":1,"total_pages":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/locations/loc-1":
			_, _ = w.Write([]byte(`{"id":"loc-1","status":"AVAILABLE","name":"Estación Sol","owner":{"name":"Ionity"},"evses":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/locations/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status_code":2003,"status_message":"not found"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/route_planner":
			_, _ = w.Write([]byte(`{"duration":15446.5,"charge_at_destination":10.0,"consumed_kwh":71.96,"cost":10.0,"legs":[{"origin":{"location":{"latitude":40.4168,"longitude":-3.7038},"charge_info":{}},"destination":{"location":{"location_id":"stop-1","name":"Atalaya","latitude":39.5387,"longitude":-2.2546,"owner":{"name":"Tesla"}},"charge_info":{"charging_time":646.7,"charge_power":100,"charge_at_arrival":40.7,"charge_at_departure":70.6,"price":0.5566,"charge_cost":10.0}}}]}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
}

func sendLines(t *testing.T, srv *httptest.Server, lines ...string) []map[string]any {
	t.Helper()
	client := reve.NewClient(reve.WithBaseURL(srv.URL), reve.WithHTTPClient(srv.Client()), reve.WithRetryDelay(0))
	var out, errOut bytes.Buffer
	if err := ServeStdio(context.Background(), client, "0.1.0-test", strings.NewReader(strings.Join(lines, "\n")+"\n"), &out, &errOut); err != nil {
		t.Fatalf("ServeStdio failed: %v", err)
	}
	var resps []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("bad JSON line %q: %v", line, err)
		}
		resps = append(resps, m)
	}
	return resps
}

func TestMCPProtocolAndTools(t *testing.T) {
	srv := newMockServer(t)
	defer srv.Close()

	resps := sendLines(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reve_stats","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"reve_search_locations","arguments":{"latitude":40.4168,"longitude":-3.7038,"radius_meters":3000,"connector_types":["ccs"]}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"reve_location_detail","arguments":{"location_id":"loc-1"}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"reve_location_detail","arguments":{"location_id":"missing"}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"reve_plan_route","arguments":{"origin_lat":40.4168,"origin_lon":-3.7038,"dest_lat":39.4699,"dest_lon":-0.3763}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"reve_list_operators","arguments":{"page":1,"per_page":20}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"reve_catalogs","arguments":{"catalog":"connectors"}}}`,
	)

	if len(resps) != 9 {
		t.Fatalf("got %d responses, want 9", len(resps))
	}

	tools := resps[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 6 {
		t.Fatalf("got %d tools, want 6", len(tools))
	}
	for _, raw := range tools {
		tool := raw.(map[string]any)
		ann := tool["annotations"].(map[string]any)
		if ann["readOnlyHint"] != true || ann["destructiveHint"] != false {
			t.Fatalf("tool %v missing readOnly annotations", tool["name"])
		}
	}

	// Missing location returns structured found:false with isError=false
	missingRes := resps[5]["result"].(map[string]any)
	if missingRes["isError"] == true {
		t.Fatalf("missing location should not crash tool: %+v", missingRes)
	}
	text := missingRes["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, `"found":false`) {
		t.Fatalf("expected found:false in %s", text)
	}

	// Route plan returns Atalaya stop
	routeText := resps[6]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(routeText, "Atalaya") {
		t.Fatalf("expected Atalaya stop in %s", routeText)
	}
}
