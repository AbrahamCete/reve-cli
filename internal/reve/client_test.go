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

func TestClientEndpoints(t *testing.T) {
	t.Run("stats, cpos, catalogs, locations, detail and route planner", func(t *testing.T) {
		var sawLocBody map[string]any
		var sawRouteBody map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/stats":
				_, _ = w.Write([]byte(`[{"title":"Operadores","count":152,"count_ocpi":59},{"title":"Emplazamientos","count":14636,"count_ocpi":14008},{"title":"Puntos de recarga","count":44867,"count_ocpi":42904},{"title":"Conectores","count":49701,"count_ocpi":47265}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/cpos":
				_, _ = w.Write([]byte(`{"data":[{"id":"cpo-1","name":"ACCIONA Recarga","source_type":"OCPI"}],"pagination":{"page":1,"per_page":20,"total_count":152,"total_pages":8}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/connector_types":
				_, _ = w.Write([]byte(`[{"code":"CHADEMO","icon":null},{"code":"IEC_62196_T2_COMBO","icon":null}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/facilities":
				_, _ = w.Write([]byte(`[{"code":"CAFE","name":"Cafetería"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/payment_methods":
				_, _ = w.Write([]byte(`[{"code":"RFID_READER","name":"Lector RFID"}]`))
			case r.Method == http.MethodGet && r.URL.Path == "/route_planner/parameters":
				_, _ = w.Write([]byte(`{"battery_capacity":"60","max_power":"100","consumption":"20","soc_origin":"100","soc_destination":"10","soc_min":"15","soc_max":"80","charging_stop_radius_meters":"1000"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/locations":
				_ = json.NewDecoder(r.Body).Decode(&sawLocBody)
				_, _ = w.Write([]byte(`{"data":[{"id":"loc-1","status":"AVAILABLE","name":"Fast Charger","address":"A-3 Km 10","postal_code":"28031","country":"ESP","owner":{"name":"Ionity"},"coordinates":{"latitude":"40.4200","longitude":"-3.7000"},"evses":[{"evse_id":"ES*ION*E1","status":"AVAILABLE","status_updated_at":"2026-12-17T10:00:00Z","connectors":[{"id":"c1","standard":"IEC_62196_T2_COMBO","format":"CABLE","max_electric_power":350000}]}]},{"id":"loc-2","status":"CHARGING","name":"Busy Charger","address":"Calle Test","postal_code":"28001","country":"ESP","owner":{"name":"Other"},"coordinates":{"latitude":"40.4170","longitude":"-3.7030"},"evses":[{"evse_id":"ES*OTH*E1","status":"CHARGING","connectors":[{"id":"c2","standard":"IEC_62196_T2_COMBO","format":"CABLE","max_electric_power":50000}]}]}],"pagination":{"page":1,"per_page":20,"total_count":2,"total_pages":1}}`))
			case r.Method == http.MethodGet && r.URL.Path == "/locations/loc-1":
				_, _ = w.Write([]byte(`{"id":"loc-1","status":"AVAILABLE","name":"Fast Charger","address":"A-3 Km 10","postal_code":"28031","country":"ESP","owner":{"name":"Ionity"},"coordinates":{"latitude":"40.4200","longitude":"-3.7000"},"opening_times":{"twentyfourseven":true},"evses":[{"evse_id":"ES*ION*E1","status":"AVAILABLE","connectors":[{"id":"c1","standard":"IEC_62196_T2_COMBO","format":"CABLE","max_electric_power":350000}]}]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/locations/missing-id":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"status_code":2003,"status_message":"Location with id: missing-id not found"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/route_planner":
				_ = json.NewDecoder(r.Body).Decode(&sawRouteBody)
				_, _ = w.Write([]byte(`{"duration":15446.5,"charge_at_destination":10.0,"consumption":119.9,"consumed_kwh":71.96,"cost":10.0,"legs":[{"origin":{"location":{"latitude":40.4168,"longitude":-3.7038},"charge_info":{"charge_at_arrival":100,"charge_at_departure":100}},"destination":{"location":{"location_id":"stop-1","name":"Atalaya del Cañavate","address":"Km 175 A-3","postal_code":"16710","latitude":39.5387,"longitude":-2.2546,"owner":{"name":"Tesla, Inc."}},"charge_info":{"charging_time":646.7,"charge_power":100,"charge_at_arrival":40.7,"charge_at_departure":70.6,"price":0.5566,"charge_cost":10.0}}},{"origin":{"location":{"location_id":"stop-1","name":"Atalaya del Cañavate","latitude":39.5387,"longitude":-2.2546,"owner":{"name":"Tesla, Inc."}},"charge_info":{"charging_time":646.7,"charge_power":100,"charge_at_arrival":40.7,"charge_at_departure":70.6,"price":0.5566,"charge_cost":10.0}},"destination":{"location":{"latitude":39.4699,"longitude":-0.3763},"charge_info":{"charge_at_arrival":10.0,"charge_at_departure":10.0}}}]}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		ctx := context.Background()

		stats, err := c.Stats(ctx)
		if err != nil || stats.Locations != 14636 || stats.Chargers != 44867 {
			t.Fatalf("Stats() = (%+v, %v)", stats, err)
		}

		cpos, err := c.Operators(ctx, 1, 20)
		if err != nil || len(cpos.Data) != 1 || cpos.Pagination.TotalCount != 152 {
			t.Fatalf("Operators() = (%+v, %v)", cpos, err)
		}

		conns, err := c.ConnectorTypes(ctx)
		if err != nil || len(conns) != 2 {
			t.Fatalf("ConnectorTypes() = (%+v, %v)", conns, err)
		}

		facs, err := c.Facilities(ctx)
		if err != nil || len(facs) != 1 {
			t.Fatalf("Facilities() = (%+v, %v)", facs, err)
		}

		pays, err := c.PaymentMethods(ctx)
		if err != nil || len(pays) != 1 {
			t.Fatalf("PaymentMethods() = (%+v, %v)", pays, err)
		}

		defaults, err := c.RouteDefaults(ctx)
		if err != nil || defaults.BatteryCapacity != 60 || defaults.MaxPower != 100 {
			t.Fatalf("RouteDefaults() = (%+v, %v)", defaults, err)
		}

		// SearchNear with AvailableOnly filters out loc-2 and sorts by distance.
		nearRes, err := c.SearchNear(ctx, NearRequest{
			Lat: 40.4168, Lon: -3.7038, RadiusMeters: 5000,
			ConnectorTypes: []string{"ccs"},
			PowerMinKW:     50,
			AvailableOnly:  true,
			PerPage:        20,
		})
		if err != nil {
			t.Fatalf("SearchNear failed: %v", err)
		}
		if len(nearRes.Locations) != 1 || nearRes.Locations[0].ID != "loc-1" {
			t.Fatalf("expected only loc-1 when AvailableOnly=true, got %+v", nearRes.Locations)
		}
		if gotTypes, ok := sawLocBody["connector_types"].([]any); !ok || len(gotTypes) != 1 || gotTypes[0] != "IEC_62196_T2_COMBO" {
			t.Fatalf("connector alias was not normalized in request body: %+v", sawLocBody)
		}

		detail, err := c.Location(ctx, "loc-1")
		if err != nil || detail.Name != "Fast Charger" || !detail.Open24x7 {
			t.Fatalf("Location(loc-1) = (%+v, %v)", detail, err)
		}

		_, err = c.Location(ctx, "missing-id")
		var nf *NotFoundError
		if !errors.As(err, &nf) {
			t.Fatalf("expected *NotFoundError for missing-id, got %T (%v)", err, err)
		}

		route, err := c.PlanRoute(ctx, RouteRequest{
			Origin:      Point{Lat: 40.4168, Lon: -3.7038},
			Destination: Point{Lat: 39.4699, Lon: -0.3763},
		})
		if err != nil {
			t.Fatalf("PlanRoute failed: %v", err)
		}
		if _, ok := sawRouteBody["filters"].(map[string]any); !ok {
			t.Fatalf("route_planner must always send filters as JSON object, got %#v", sawRouteBody["filters"])
		}
		if len(route.ChargingStops) != 1 || route.ChargingStops[0].Name != "Atalaya del Cañavate" || route.CostEUR != 10.0 {
			t.Fatalf("unexpected route plan: %+v", route)
		}
	})

	t.Run("transient 503 retries once; 403 and 429 stop immediately", func(t *testing.T) {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "stats") {
				if calls.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				_, _ = w.Write([]byte(`[{"title":"Operadores","count":152,"count_ocpi":59}]`))
				return
			}
			calls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		defer srv.Close()

		c := NewClient(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()), WithRetryDelay(0))
		if _, err := c.Stats(context.Background()); err != nil || calls.Load() != 2 {
			t.Fatalf("expected 1 retry to succeed on 503: calls=%d err=%v", calls.Load(), err)
		}

		calls.Store(0)
		_, err := c.ConnectorTypes(context.Background())
		var ue *UpstreamError
		if !errors.As(err, &ue) || !ue.Blocked || calls.Load() != 1 {
			t.Fatalf("expected immediate stop on 429: calls=%d err=%v", calls.Load(), err)
		}
	})
}

func TestClientLive(t *testing.T) {
	if testing.Short() || os.Getenv("REVE_LIVE") != "1" {
		t.Skip("set REVE_LIVE=1 and omit -short to run live REVE API tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	c := NewClient()
	stats, err := c.Stats(ctx)
	if err != nil {
		t.Fatalf("live Stats() failed: %v", err)
	}
	if stats.Locations < 1000 || stats.Chargers < 1000 {
		t.Fatalf("unexpected live stats: %+v", stats)
	}

	near, err := c.SearchNear(ctx, NearRequest{
		Lat: 40.4168, Lon: -3.7038, RadiusMeters: 5000,
		ConnectorTypes: []string{"ccs"},
		PowerMinKW:     50,
		PerPage:        5,
	})
	if err != nil || len(near.Locations) == 0 {
		t.Fatalf("live SearchNear() failed: len=%d err=%v", len(near.Locations), err)
	}

	detail, err := c.Location(ctx, near.Locations[0].ID)
	if err != nil || detail.ID != near.Locations[0].ID {
		t.Fatalf("live Location() failed: %+v err=%v", detail, err)
	}
}
