package reve

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestClientEndpointsAndRegressions(t *testing.T) {
	t.Run("happy paths + L6 same-EVSE matching availability + M1 strict radius + H2 explicit zero SoC", func(t *testing.T) {
		var sawLocBody map[string]any
		var sawRouteBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/stats":
				_, _ = w.Write([]byte(`[{"title":"Operadores","count":152,"count_ocpi":59},{"title":"Emplazamientos","count":14636,"count_ocpi":14008},{"title":"Puntos de recarga","count":44867,"count_ocpi":42904},{"title":"Conectores","count":49701,"count_ocpi":47265}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/cpos":
				_, _ = w.Write([]byte(`{"data":[{"id":"cpo-1","name":"ACCIONA Recarga","source_type":"OCPI"}],"pagination":{"page":1,"per_page":20,"total_count":152,"total_pages":8}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/connector_types":
				_, _ = w.Write([]byte(`[{"code":"CHADEMO"},{"code":"IEC_62196_T2_COMBO"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/facilities":
				_, _ = w.Write([]byte(`[{"code":"CAFE","name":"Cafetería"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/payment_methods":
				_, _ = w.Write([]byte(`[{"code":"RFID_READER","name":"Lector RFID"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/route_planner/parameters":
				_, _ = w.Write([]byte(`{"battery_capacity":"60","max_power":"100","consumption":"20","soc_origin":"100","soc_destination":"10","soc_min":"15","soc_max":"80","charging_stop_radius_meters":"1000"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/locations":
				_ = json.NewDecoder(r.Body).Decode(&sawLocBody)
				// loc-good: within 3000m AND same EVSE has AVAILABLE CCS 150kW
				// loc-mismatch (L6): busy 150kW CCS + available 22kW Type 2 -> must NOT match CCS 150kW available
				// loc-far (M1): 3050m away -> must be excluded for radius 3000m
				// loc-nocoord (M1): missing coordinates -> must be excluded for strict near
				_, _ = w.Write([]byte(`{"data":[
					{"id":"loc-good","status":"AVAILABLE","name":"Fast OK","owner":{"name":"Ionity"},"coordinates":{"latitude":"40.4200","longitude":"-3.7000"},"evses":[{"evse_id":"E1","status":"AVAILABLE","connectors":[{"id":"c1","standard":"IEC_62196_T2_COMBO","max_electric_power":150000}]}]},
					{"id":"loc-mismatch","status":"AVAILABLE","name":"Wrong EVSE","owner":{"name":"Other"},"coordinates":{"latitude":"40.4170","longitude":"-3.7030"},"evses":[{"evse_id":"E2","status":"CHARGING","connectors":[{"id":"c2","standard":"IEC_62196_T2_COMBO","max_electric_power":150000}]},{"evse_id":"E3","status":"AVAILABLE","connectors":[{"id":"c3","standard":"IEC_62196_T2","max_electric_power":22000}]}]},
					{"id":"loc-far","status":"AVAILABLE","name":"Too Far","owner":{"name":"Other"},"coordinates":{"latitude":"40.4443","longitude":"-3.7038"},"evses":[{"evse_id":"E4","status":"AVAILABLE","connectors":[{"id":"c4","standard":"IEC_62196_T2_COMBO","max_electric_power":150000}]}]},
					{"id":"loc-nocoord","status":"AVAILABLE","name":"No Coords","owner":{"name":"Other"},"evses":[{"evse_id":"E5","status":"AVAILABLE","connectors":[{"id":"c5","standard":"IEC_62196_T2_COMBO","max_electric_power":150000}]}]}
				],"pagination":{"page":1,"per_page":20,"next":2,"total_count":40,"total_pages":2}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/locations/loc-good":
				_, _ = w.Write([]byte(`{"id":"loc-good","status":"AVAILABLE","name":"Fast OK","opening_times":{"twentyfourseven":true},"evses":[]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/locations/missing-id":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"status_code":2003,"status_message":"Location not found"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/route_planner":
				_ = json.NewDecoder(r.Body).Decode(&sawRouteBody)
				_, _ = w.Write([]byte(`{"duration":15446.5,"charge_at_destination":10.0,"consumed_kwh":71.96,"cost":10.0,"legs":[{"origin":{"location":{"latitude":40.4168,"longitude":-3.7038},"charge_info":{}},"destination":{"location":{"location_id":"stop-1","name":"Atalaya","latitude":39.5387,"longitude":-2.2546,"owner":{"name":"Tesla"}},"charge_info":{"charging_time":646.7,"charge_power":100,"charge_at_arrival":40.7,"charge_at_departure":70.6,"price":0.5566,"charge_cost":10.0}}}]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		ctx := context.Background()

		nearRes, err := c.SearchNear(ctx, NearRequest{
			Lat: 40.4168, Lon: -3.7038, RadiusMeters: 3000,
			ConnectorTypes: []string{"ccs"},
			PowerMinKW:     150,
			AvailableOnly:  true,
			Page:           1,
			PerPage:        20,
		})
		if err != nil {
			t.Fatalf("SearchNear failed: %v", err)
		}
		if len(nearRes.Locations) != 1 || nearRes.Locations[0].ID != "loc-good" {
			t.Fatalf("expected only loc-good (strict radius + same-EVSE match), got %+v", nearRes.Locations)
		}
		if nearRes.ReturnedCount != 1 || !nearRes.PageLocalFilter || !nearRes.HasMorePages {
			t.Fatalf("expected honest page-local metadata, got %+v", nearRes)
		}

		// H2: explicit zero SoC is preserved in request body (not reset to 10/15!)
		_, err = c.PlanRoute(ctx, RouteRequest{
			Origin:         Point{Lat: 40.4168, Lon: -3.7038},
			Destination:    Point{Lat: 39.4699, Lon: -0.3763},
			SOCDestination: Float64Ptr(0),
			SOCMin:         Float64Ptr(0),
		})
		if err != nil {
			t.Fatalf("PlanRoute failed: %v", err)
		}
		if sawRouteBody["soc_destination"].(float64) != 0 || sawRouteBody["soc_min"].(float64) != 0 {
			t.Fatalf("explicit zero SoC was overwritten: %+v", sawRouteBody)
		}
	})

	t.Run("H4 cross-origin redirect is blocked", func(t *testing.T) {
		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("cross-origin target must never be contacted")
			w.WriteHeader(http.StatusOK)
		}))
		defer second.Close()

		first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, second.URL+"/steal", http.StatusTemporaryRedirect)
		}))
		defer first.Close()

		c := NewClient(WithBaseURL(first.URL), WithHTTPClient(first.Client()), WithRetryDelay(0))
		_, err := c.Stats(context.Background())
		if err == nil || !strings.Contains(err.Error(), "cross-origin redirect") {
			t.Fatalf("expected cross-origin redirect block, got %v", err)
		}
	})

	t.Run("M6 malformed 200 responses and mismatched detail ID fail as UpstreamError", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			path string
			body string
			call func(*Client) error
		}{
			{"null stats", "/stats", "null", func(c *Client) error { _, err := c.Stats(context.Background()); return err }},
			{"unknown stats", "/stats", `[{"title":"Unknown","count":1}]`, func(c *Client) error { _, err := c.Stats(context.Background()); return err }},
			{"missing data in search", "/locations", `{"message":"unavailable"}`, func(c *Client) error {
				_, err := c.SearchBox(context.Background(), BoxRequest{BBox: BBox{LatNE: 41, LonNE: -3, LatSW: 40, LonSW: -4}, Page: 1, PerPage: 10})
				return err
			}},
			{"mismatched detail id", "/locations/want-id", `{"id":"other-id"}`, func(c *Client) error { _, err := c.Location(context.Background(), "want-id"); return err }},
			{"empty detail object", "/locations/want-id", `{}`, func(c *Client) error { _, err := c.Location(context.Background(), "want-id"); return err }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(tc.body))
				}))
				c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
				err := tc.call(c)
				srv.Close()
				var ue *UpstreamError
				if !errors.As(err, &ue) {
					t.Fatalf("expected *UpstreamError, got %T (%v)", err, err)
				}
			})
		}
	})

	t.Run("M7 non-detail 404 returns UpstreamError (not NotFoundError)", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		_, err := c.Stats(context.Background())
		var nf *NotFoundError
		var ue *UpstreamError
		if errors.As(err, &nf) || !errors.As(err, &ue) {
			t.Fatalf("stats 404 must be *UpstreamError, got %T (%v)", err, err)
		}
	})

	t.Run("L3 429 classified at headers before slow body and never retried", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(http.StatusTooManyRequests)
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			// Simulate stalled body after 429 headers.
			time.Sleep(300 * time.Millisecond)
		}))
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		_, err := c.Stats(ctx)
		var ue *UpstreamError
		if !errors.As(err, &ue) || !ue.Blocked || ue.RetryAfter != "60" || calls.Load() != 1 {
			t.Fatalf("expected immediate Blocked 429 at headers: calls=%d err=%+v", calls.Load(), err)
		}
	})

	t.Run("H2/M8/L5 validation rejects negative power, inverted bounds, bad SoC, dot IDs", func(t *testing.T) {
		c := NewClient()
		if _, err := c.Location(context.Background(), ".."); err == nil {
			t.Fatalf("expected dot-segment id rejection")
		}
		if _, err := c.PlanRoute(context.Background(), RouteRequest{
			Origin: Point{Lat: 40, Lon: -3}, Destination: Point{Lat: 39, Lon: 0},
			BatteryCapacityKWh: Float64Ptr(-10),
		}); err == nil {
			t.Fatalf("expected negative battery rejection")
		}
		if _, err := c.PlanRoute(context.Background(), RouteRequest{
			Origin: Point{Lat: 40, Lon: -3}, Destination: Point{Lat: 39, Lon: 0},
			SOCMin: Float64Ptr(90), SOCMax: Float64Ptr(50),
		}); err == nil {
			t.Fatalf("expected soc_min > soc_max rejection")
		}
	})
}

func TestClientLive(t *testing.T) {
	if testing.Short() || os.Getenv("REVE_LIVE") != "1" {
		t.Skip("set REVE_LIVE=1 and omit -short to run live REVE API tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	c := NewClient()
	stats, err := c.Stats(ctx)
	if err != nil || stats.Locations < 1000 {
		t.Fatalf("live Stats() failed: %+v %v", stats, err)
	}

	near, err := c.SearchNear(ctx, NearRequest{
		Lat: 40.4168, Lon: -3.7038, RadiusMeters: 5000,
		ConnectorTypes: []string{"ccs"},
		PowerMinKW:     50,
		Page:           1,
		PerPage:        5,
	})
	if err != nil || len(near.Locations) == 0 {
		t.Fatalf("live SearchNear() failed: len=%d err=%v", len(near.Locations), err)
	}

	detail, err := c.Location(ctx, near.Locations[0].ID)
	if err != nil || detail.ID != near.Locations[0].ID {
		t.Fatalf("live Location() failed: %+v err=%v", detail, err)
	}

	// H1 live regression: impossible schuko 150kW route must return *NoRouteError, NEVER success!
	_, err = c.PlanRoute(ctx, RouteRequest{
		Origin:         Point{Lat: 40.4168, Lon: -3.7038},
		Destination:    Point{Lat: 39.4699, Lon: -0.3763},
		ConnectorTypes: []string{"schuko"},
		PowerMinKW:     150,
	})
	var nre *NoRouteError
	if !errors.As(err, &nre) {
		t.Fatalf("live impossible route must return *NoRouteError, got %T (%v)", err, err)
	}
}
