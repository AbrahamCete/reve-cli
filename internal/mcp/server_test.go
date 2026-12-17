package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

func newMockServer(t *testing.T, routeDelay time.Duration, calls *atomic.Int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls != nil {
			calls.Add(1)
		}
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
			if routeDelay > 0 {
				select {
				case <-time.After(routeDelay):
				case <-r.Context().Done():
					return
				}
			}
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
	srv := newMockServer(t, 0, nil)
	defer srv.Close()

	resps := sendLines(t, srv,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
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

	byID := map[float64]map[string]any{}
	for _, r := range resps {
		if id, ok := r["id"].(float64); ok {
			byID[id] = r
		}
	}

	if byID[1]["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("expected 2025-06-18 negotiated, got %+v", byID[1])
	}
	tools := byID[2]["result"].(map[string]any)["tools"].([]any)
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

	missingRes := byID[6]["result"].(map[string]any)
	if missingRes["isError"] == true {
		t.Fatalf("missing location should not crash tool: %+v", missingRes)
	}
	if !strings.Contains(missingRes["content"].([]any)[0].(map[string]any)["text"].(string), `"found":false`) {
		t.Fatalf("expected found:false in %+v", missingRes)
	}
}

func TestMCPAuditRegressions(t *testing.T) {
	var calls atomic.Int32
	srv := newMockServer(t, 0, &calls)
	defer srv.Close()

	t.Run("M10 notifications suppressed and invalid JSON-RPC envelopes rejected with -32600", func(t *testing.T) {
		calls.Store(0)
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","method":"ping"}`,
			`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"reve_stats","arguments":{}}}`,
			`{"jsonrpc":"2.0","id":null,"method":"ping"}`,
			`{"jsonrpc":"2.0","id":1.5,"method":"ping"}`,
			`{"jsonrpc":"1.0","id":1,"method":"ping"}`,
			`{}`,
			`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`,
			`{not json`,
		)
		if calls.Load() != 0 {
			t.Fatalf("ID-less tools/call must not execute HTTP requests, got %d calls", calls.Load())
		}
		if len(resps) != 6 {
			t.Fatalf("expected 6 error responses (2 notifications silent), got %d: %+v", len(resps), resps)
		}
		for i := 0; i < 5; i++ {
			if code := resps[i]["error"].(map[string]any)["code"].(float64); code != -32600 {
				t.Fatalf("resp[%d] code = %v, want -32600", i, code)
			}
		}
		if code := resps[5]["error"].(map[string]any)["code"].(float64); code != -32700 {
			t.Fatalf("syntax error code = %v, want -32700", code)
		}
	})

	t.Run("M12 strict schema rejects unknown fields, non-object args, null bool, negative radius, mixed center+bbox with -32602", func(t *testing.T) {
		resps := sendLines(t, srv,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"reve_stats","arguments":42}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"reve_search_locations","arguments":{"latitude":40.4,"longitude":-3.7,"availabe_only":true}}}`,
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"reve_search_locations","arguments":{"latitude":40.4,"longitude":-3.7,"available_only":null}}}`,
			`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"reve_search_locations","arguments":{"latitude":40.4,"longitude":-3.7,"radius_meters":-10}}}`,
			`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"reve_search_locations","arguments":{"latitude":40.4,"longitude":-3.7,"latitude_ne":41,"longitude_ne":-3,"latitude_sw":40,"longitude_sw":-4}}}`,
		)
		for i, r := range resps {
			errObj, ok := r["error"].(map[string]any)
			if !ok || errObj["code"].(float64) != -32602 {
				t.Fatalf("case %d: expected JSON-RPC -32602, got %+v", i+1, r)
			}
		}
	})

	t.Run("M13 ping replies promptly while slow route runs and notifications/cancelled aborts it", func(t *testing.T) {
		slowSrv := newMockServer(t, 400*time.Millisecond, nil)
		defer slowSrv.Close()

		start := time.Now()
		resps := sendLines(t, slowSrv,
			`{"jsonrpc":"2.0","id":100,"method":"tools/call","params":{"name":"reve_plan_route","arguments":{"origin_lat":40.4168,"origin_lon":-3.7038,"dest_lat":39.4699,"dest_lon":-0.3763}}}`,
			`{"jsonrpc":"2.0","id":101,"method":"ping"}`,
			`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":100}}`,
		)
		elapsed := time.Since(start)
		if elapsed > 250*time.Millisecond {
			t.Fatalf("expected cancellation to finish well under 400ms route delay, took %v", elapsed)
		}
		if len(resps) != 1 || resps[0]["id"].(float64) != 101 {
			t.Fatalf("expected only ping response (101) after cancelling 100, got %+v", resps)
		}
	})
}
