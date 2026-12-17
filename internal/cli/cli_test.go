package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

func newMockREVEServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/stats":
			_, _ = w.Write([]byte(`[{"title":"Operadores","count":152,"count_ocpi":59},{"title":"Emplazamientos","count":14636,"count_ocpi":14008},{"title":"Puntos de recarga","count":44867,"count_ocpi":42904},{"title":"Conectores","count":49701,"count_ocpi":47265}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/cpos":
			_, _ = w.Write([]byte(`{"data":[{"id":"cpo-1","name":"ACCIONA Recarga","source_type":"OCPI"}],"pagination":{"page":1,"per_page":20,"total_count":152,"total_pages":8}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/connector_types":
			_, _ = w.Write([]byte(`[{"code":"IEC_62196_T2_COMBO","icon":null}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/facilities":
			_, _ = w.Write([]byte(`[{"code":"CAFE","name":"Cafetería"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/payment_methods":
			_, _ = w.Write([]byte(`[{"code":"RFID_READER","name":"Lector RFID"}]`))
		case r.Method == http.MethodGet && r.URL.Path == "/route_planner/parameters":
			_, _ = w.Write([]byte(`{"battery_capacity":"60","max_power":"100","consumption":"20","soc_origin":"100","soc_destination":"10","soc_min":"15","soc_max":"80","charging_stop_radius_meters":"1000"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/locations":
			_, _ = w.Write([]byte(`{"data":[{"id":"loc-1","status":"AVAILABLE","name":"Estación Sol","address":"Calle Mayor 1","postal_code":"28013","country":"ESP","owner":{"name":"Ionity"},"coordinates":{"latitude":"40.4170","longitude":"-3.7040"},"evses":[{"evse_id":"ES*ION*E1","status":"AVAILABLE","status_updated_at":"2026-12-17T10:00:00Z","connectors":[{"id":"c1","standard":"IEC_62196_T2_COMBO","format":"CABLE","max_electric_power":150000,"tariffs":[{"tariff":{"currency":"EUR","elements":[{"price_components":[{"type":"ENERGY","price":0.5,"vat":21}]}]}}]}]}]}],"pagination":{"page":1,"per_page":20,"total_count":1,"total_pages":1}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/locations/loc-1":
			_, _ = w.Write([]byte(`{"id":"loc-1","status":"AVAILABLE","name":"Estación Sol","address":"Calle Mayor 1","postal_code":"28013","country":"ESP","owner":{"name":"Ionity"},"coordinates":{"latitude":"40.4170","longitude":"-3.7040"},"opening_times":{"twentyfourseven":true},"evses":[{"evse_id":"ES*ION*E1","status":"AVAILABLE","connectors":[{"id":"c1","standard":"IEC_62196_T2_COMBO","format":"CABLE","max_electric_power":150000}]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/locations/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status_code":2003,"status_message":"Location with id: missing not found"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/route_planner":
			_, _ = w.Write([]byte(`{"duration":15446.5,"charge_at_destination":10.0,"consumption":119.9,"consumed_kwh":71.96,"cost":10.0,"legs":[{"origin":{"location":{"latitude":40.4168,"longitude":-3.7038},"charge_info":{"charge_at_arrival":100,"charge_at_departure":100}},"destination":{"location":{"location_id":"stop-1","name":"Atalaya del Cañavate","address":"Km 175 A-3","postal_code":"16710","latitude":39.5387,"longitude":-2.2546,"owner":{"name":"Tesla, Inc."}},"charge_info":{"charging_time":646.7,"charge_power":100,"charge_at_arrival":40.7,"charge_at_departure":70.6,"price":0.5566,"charge_cost":10.0}}}]}`))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
}

func runTestCLI(t *testing.T, srv *httptest.Server, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	client := reve.NewClient(reve.WithBaseURL(srv.URL), reve.WithHTTPClient(srv.Client()), reve.WithRetryDelay(0))
	app := NewApp(AppConfig{
		Client:  client,
		Stdin:   strings.NewReader(""),
		Stdout:  &out,
		Stderr:  &errOut,
		Version: BuildInfo{Version: "0.1.0-test", Commit: "abc1234", Date: "2026-12-17"},
	})
	return app.Run(args), out.String(), errOut.String()
}

func TestCLICommands(t *testing.T) {
	srv := newMockREVEServer(t)
	defer srv.Close()

	t.Run("stats JSON and human", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "stats")
		if code != ExitOK || stderr != "" {
			t.Fatalf("stats = (%d, stderr=%s)", code, stderr)
		}
		var s reve.Stats
		if err := json.Unmarshal([]byte(stdout), &s); err != nil || s.Locations != 14636 {
			t.Fatalf("invalid stats JSON: %v\n%s", err, stdout)
		}

		code, stdout, _ = runTestCLI(t, srv, "stats", "--human")
		if code != ExitOK || !strings.Contains(stdout, "14636") {
			t.Fatalf("stats --human = (%d, %q)", code, stdout)
		}
	})

	t.Run("near by city and by coordinates", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "near", "--city", "madrid", "--connector", "ccs", "--min-power", "50", "--available")
		if code != ExitOK || stderr != "" {
			t.Fatalf("near = (%d, stderr=%s)", code, stderr)
		}
		var res reve.SearchResult
		if err := json.Unmarshal([]byte(stdout), &res); err != nil || len(res.Locations) != 1 || res.Locations[0].ID != "loc-1" {
			t.Fatalf("unexpected near result: %v\n%s", err, stdout)
		}

		code, stdout, _ = runTestCLI(t, srv, "near", "--at", "40.4168,-3.7038", "--human")
		if code != ExitOK || !strings.Contains(stdout, "Estación Sol") {
			t.Fatalf("near --human = (%d, %q)", code, stdout)
		}
	})

	t.Run("box search and validation", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "box", "--ne", "40.50,-3.55", "--sw", "40.30,-3.85")
		if code != ExitOK || stderr != "" || !strings.Contains(stdout, "Estación Sol") {
			t.Fatalf("box = (%d, out=%s, err=%s)", code, stdout, stderr)
		}

		code, _, _ = runTestCLI(t, srv, "box")
		if code != ExitUsage {
			t.Fatalf("box without corners = %d, want %d", code, ExitUsage)
		}
	})

	t.Run("show found and 404 not found", func(t *testing.T) {
		code, stdout, _ := runTestCLI(t, srv, "show", "loc-1", "--human")
		if code != ExitOK || !strings.Contains(stdout, "Estación Sol") || !strings.Contains(stdout, "24/7") {
			t.Fatalf("show loc-1 = (%d, %q)", code, stdout)
		}

		code, _, stderr := runTestCLI(t, srv, "show", "missing")
		if code != ExitNotFound || !strings.Contains(stderr, "not_found") {
			t.Fatalf("show missing = (%d, %q)", code, stderr)
		}
	})

	t.Run("route with city names", func(t *testing.T) {
		code, stdout, stderr := runTestCLI(t, srv, "route", "--from", "madrid", "--to", "valencia")
		if code != ExitOK || stderr != "" {
			t.Fatalf("route = (%d, stderr=%s)", code, stderr)
		}
		var plan reve.RoutePlan
		if err := json.Unmarshal([]byte(stdout), &plan); err != nil || len(plan.ChargingStops) != 1 {
			t.Fatalf("unexpected route plan: %v\n%s", err, stdout)
		}

		code, stdout, _ = runTestCLI(t, srv, "route", "--from", "madrid", "--to", "valencia", "--human")
		if code != ExitOK || !strings.Contains(stdout, "Atalaya del Cañavate") {
			t.Fatalf("route --human = (%d, %q)", code, stdout)
		}
	})

	t.Run("cpos, catalog, version, help and mcp wiring", func(t *testing.T) {
		for _, args := range [][]string{
			{"cpos"},
			{"cpos", "--human"},
			{"catalog", "connectors"},
			{"catalog", "facilities"},
			{"catalog", "payments"},
			{"catalog", "route-defaults"},
			{"version"},
			{"version", "--human"},
			{"--help"},
		} {
			code, _, stderr := runTestCLI(t, srv, args...)
			if code != ExitOK {
				t.Fatalf("args %v failed: code=%d stderr=%s", args, code, stderr)
			}
		}

		code, _, _ := runTestCLI(t, srv, "catalog", "invalid")
		if code != ExitUsage {
			t.Fatalf("invalid catalog = %d, want %d", code, ExitUsage)
		}

		var out, errOut bytes.Buffer
		called := false
		app := NewApp(AppConfig{
			Client: reve.NewClient(reve.WithBaseURL(srv.URL), reve.WithHTTPClient(srv.Client())),
			Stdout: &out,
			Stderr: &errOut,
			MCPRunner: func(_ context.Context, _ *reve.Client, _ string, _ io.Reader, _, _ io.Writer) error {
				called = true
				return nil
			},
		})
		if code := app.Run([]string{"mcp"}); code != ExitOK || !called {
			t.Fatalf("mcp run = (%d, called=%v)", code, called)
		}
	})

	t.Run("audit regressions: M8/M9/L4/L5 stray args, bad flags, -- terminator, ANSI escape, route-defaults human", func(t *testing.T) {
		for _, bad := range [][]string{
			{"stats", "bogus"},
			{"stats", "--timeout", "-1s"},
			{"stats", "--human", "false"},
			{"near", "--city", "madrid", "--available", "false"},
			{"near", "--city", "madrid", "--at", "40.4,-3.7"},
			{"near", "--city", "madrid", "--connector", "--available"},
			{"near", "--city", "madrid", "--page", "-1"},
			{"near", "--city", "madrid", "--limit", "0"},
			{"cpos", "--page", "0"},
			{"version", "oops"},
			{"mcp", "garbage"},
			{"show", ".."},
		} {
			code, _, _ := runTestCLI(t, srv, bad...)
			if code != ExitUsage {
				t.Fatalf("args %v: got exit %d, want ExitUsage (%d)", bad, code, ExitUsage)
			}
		}

		// Trailing `--` terminator must be consumed cleanly.
		code, stdout, stderr := runTestCLI(t, srv, "show", "loc-1", "--")
		if code != ExitOK || !strings.Contains(stdout, "Estación Sol") {
			t.Fatalf("show loc-1 -- failed: (%d, out=%s, err=%s)", code, stdout, stderr)
		}

		// catalog route-defaults --human renders text (L5).
		code, stdout, _ = runTestCLI(t, srv, "catalog", "route-defaults", "--human")
		if code != ExitOK || !strings.Contains(stdout, "REVE Route Planner Defaults") {
			t.Fatalf("catalog route-defaults --human = (%d, %q)", code, stdout)
		}

		// Negative longitude still works seamlessly.
		code, stdout, stderr = runTestCLI(t, srv, "near", "--lat", "40.4168", "--lon", "-3.7038")
		if code != ExitOK || !strings.Contains(stdout, "Estación Sol") {
			t.Fatalf("near negative lon failed: (%d, err=%s)", code, stderr)
		}

		// L4: ANSI escapes sanitized in human mode.
		if got := sanitizeTerminal("Evil\x1b[31mRed\nLine"); strings.Contains(got, "\x1b") || strings.Contains(got, "\n") {
			t.Fatalf("ANSI/control chars not sanitized: %q", got)
		}
	})

	t.Run("REVE_BASE_URL rejects non-loopback hosts and allows localhost", func(t *testing.T) {
		t.Setenv("REVE_BASE_URL", "https://evil.example.com")
		var out, errOut bytes.Buffer
		app := NewApp(AppConfig{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut})
		if code := app.Run([]string{"stats"}); code != ExitUsage || !strings.Contains(errOut.String(), "loopback") {
			t.Fatalf("expected ExitUsage for non-loopback REVE_BASE_URL, got code=%d stderr=%q", code, errOut.String())
		}
		errOut.Reset()
		if code := app.Run([]string{"mcp"}); code != ExitUsage {
			t.Fatalf("expected ExitUsage on mcp for non-loopback REVE_BASE_URL, got code=%d", code)
		}

		t.Setenv("REVE_BASE_URL", srv.URL)
		out.Reset()
		errOut.Reset()
		app2 := NewApp(AppConfig{Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut})
		if code := app2.Run([]string{"stats"}); code != ExitOK {
			t.Fatalf("expected ExitOK for loopback REVE_BASE_URL, got code=%d stderr=%q", code, errOut.String())
		}
	})
}
