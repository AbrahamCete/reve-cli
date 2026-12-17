package reve

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func TestBoundingBoxAndHaversine(t *testing.T) {
	t.Run("bbox encloses Madrid 200km radius without excluding in-range points (L1)", func(t *testing.T) {
		box, err := BoundingBox(40.4168, -3.7038, 200000)
		if err != nil {
			t.Fatalf("BoundingBox failed: %v", err)
		}
		// Codex L1 reproduction: (40.44085313, -1.34119174) is 199,990m away.
		if -1.34119174 > box.LonNE {
			t.Fatalf("in-range point lon -1.34119174 excluded by LonNE=%v", box.LonNE)
		}
	})

	t.Run("pole crossing covers all longitudes and antipodes never return NaN (L1)", func(t *testing.T) {
		box, err := BoundingBox(89.99, 0, 3000)
		if err != nil {
			t.Fatalf("pole bbox failed: %v", err)
		}
		if box.LonSW != -180 || box.LonNE != 180 {
			t.Fatalf("pole bbox must span [-180,180], got [%v,%v]", box.LonSW, box.LonNE)
		}

		d := HaversineMeters(2.5, 0, -2.5, 180)
		if math.IsNaN(d) || math.IsInf(d, 0) {
			t.Fatalf("antipode Haversine produced %v", d)
		}
	})

	t.Run("invalid coordinates, sub-1m radius, and antimeridian wrap rejected", func(t *testing.T) {
		for _, tc := range []struct {
			lat, lon, radius float64
		}{
			{95, -3.7, 1000},
			{40.4, -200, 1000},
			{40.4, -3.7, 0},
			{40.4, -3.7, 0.1}, // M8: sub-1m rejected
			{40.4, -3.7, -500},
			{40.4, -3.7, 300000},
			{0, 179.99, 3000}, // L1: antimeridian wrap rejected explicitly
		} {
			if _, err := BoundingBox(tc.lat, tc.lon, tc.radius); err == nil {
				t.Fatalf("expected error for (%v, %v, %v)", tc.lat, tc.lon, tc.radius)
			}
		}
	})

	t.Run("connector alias normalization", func(t *testing.T) {
		tests := []struct{ in, want string }{
			{"ccs", "IEC_62196_T2_COMBO"},
			{"CCS2", "IEC_62196_T2_COMBO"},
			{"type2", "IEC_62196_T2"},
			{"chademo", "CHADEMO"},
			{"schuko", "DOMESTIC_F"},
			{"IEC_62196_T2_COMBO", "IEC_62196_T2_COMBO"},
		}
		for _, tt := range tests {
			if got := NormalizeConnectorCode(tt.in); got != tt.want {
				t.Fatalf("NormalizeConnectorCode(%q) = %q, want %q", tt.in, got, tt.want)
			}
		}
	})
}

func TestNormalizeLocationRegressions(t *testing.T) {
	t.Run("M3 conditional tariff, null price, missing VAT, and non-EUR currency", func(t *testing.T) {
		rawJSON := `{
			"id": "loc-tariff",
			"name": "Tariff Test",
			"coordinates": {"latitude": "40.454086", "longitude": "-3.6553097"},
			"evses": [
				{
					"evse_id": "E1",
					"status": "AVAILABLE",
					"status_updated_at": "2026-01-01T10:00:00+02:00",
					"connectors": [
						{
							"id": "c-cond",
							"standard": "IEC_62196_T2_COMBO",
							"max_electric_power": 150000,
							"tariffs": [
								{
									"tariff": {
										"currency": "EUR",
										"elements": [
											{
												"price_components": [{"type": "ENERGY", "price": null, "vat": 21}],
												"restrictions": {"start_time": "00:00", "end_time": "23:59"}
											},
											{
												"price_components": [{"type": "ENERGY", "price": 0.33, "vat": 21}],
												"restrictions": {"start_time": "04:00", "end_time": "10:00"}
											},
											{
												"price_components": [{"type": "ENERGY", "price": 0.54, "vat": 21}],
												"restrictions": {"start_time": "10:00", "end_time": "23:00"}
											}
										]
									}
								},
								{
									"tariff": {
										"currency": "USD",
										"elements": [
											{"price_components": [{"type": "ENERGY", "price": 0.01, "vat": 0}]}
										]
									}
								}
							]
						},
						{
							"id": "c-novat",
							"standard": "IEC_62196_T2",
							"max_electric_power": 22000,
							"tariffs": [
								{
									"tariff": {
										"currency": "EUR",
										"elements": [
											{"price_components": [{"type": "ENERGY", "price": 0.20, "vat": null}]}
										]
									}
								}
							]
						}
					]
				},
				{
					"evse_id": "E2",
					"status": "AVAILABLE",
					"status_updated_at": "2026-01-01T09:00:00Z",
					"connectors": []
				}
			]
		}`

		var raw RawLocation
		if err := json.Unmarshal([]byte(rawJSON), &raw); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}

		loc := NormalizeLocation(raw, &Point{Lat: 40.4168, Lon: -3.7038})
		// M4: opening_times omitted -> Open24x7 must be nil (not false!)
		if loc.Open24x7 != nil {
			t.Fatalf("Open24x7 = %v, want nil when opening_times omitted", *loc.Open24x7)
		}
		// M3: null price ignored, USD ignored, VAT-less component does not invent tax-inclusive EUR;
		// min price = 0.33 * 1.21 = 0.3993 and ConditionalPrice = true.
		if loc.MinEnergyPriceEUR == nil || math.Abs(*loc.MinEnergyPriceEUR-0.3993) > 0.0001 {
			t.Fatalf("MinEnergyPriceEUR = %v, want 0.3993", loc.MinEnergyPriceEUR)
		}
		if !loc.ConditionalPrice {
			t.Fatalf("expected ConditionalPrice=true for time-restricted tariff")
		}
		// VAT-less connector must expose ex-VAT price but nil tax-inclusive price.
		cNoVAT := loc.EVSEs[0].Connectors[1]
		if cNoVAT.EnergyPriceEUR != nil || cNoVAT.EnergyPriceNoVAT == nil || *cNoVAT.EnergyPriceNoVAT != 0.20 {
			t.Fatalf("missing VAT should omit EnergyPriceEUR and preserve ExVAT: %+v", cNoVAT)
		}
		// L2: 09:00:00Z is later than 10:00:00+02:00 (08:00:00Z).
		if loc.LatestStatusUpdate != "2026-01-01T09:00:00Z" {
			t.Fatalf("LatestStatusUpdate = %q, want 2026-01-01T09:00:00Z", loc.LatestStatusUpdate)
		}
	})

	t.Run("M1 missing latitude does not turn into (0, lon); valid (0,0) preserved", func(t *testing.T) {
		var partial, zero RawLocation
		_ = json.Unmarshal([]byte(`{"id":"p","name":"P","coordinates":{"longitude":"-3.1"}}`), &partial)
		_ = json.Unmarshal([]byte(`{"id":"z","name":"Z","coordinates":{"latitude":"0","longitude":"0"}}`), &zero)

		if loc := NormalizeLocation(partial, nil); loc.Coordinates != nil {
			t.Fatalf("partial coordinates must be nil, got %+v", loc.Coordinates)
		}
		if loc := NormalizeLocation(zero, nil); loc.Coordinates == nil || loc.Coordinates.Lat != 0 || loc.Coordinates.Lon != 0 {
			t.Fatalf("valid (0,0) coordinates must be preserved, got %+v", loc.Coordinates)
		}
	})
}

func nf(v float64) NullableFloat {
	return NullableFloat{Value: v, Valid: true}
}

func TestNormalizeRoutePlanRegressions(t *testing.T) {
	madrid := Point{Lat: 40.4168, Lon: -3.7038}
	valencia := Point{Lat: 39.4699, Lon: -0.3763}

	t.Run("H1 empty route and infeasible negative SoC return NoRouteError", func(t *testing.T) {
		_, err := NormalizeRoutePlan(madrid, valencia, 10, RawRouteResponse{Duration: nf(0), Legs: nil})
		var nre *NoRouteError
		if !errors.As(err, &nre) {
			t.Fatalf("expected *NoRouteError for 0 legs, got %T (%v)", err, err)
		}

		_, err = NormalizeRoutePlan(madrid, valencia, 10, RawRouteResponse{
			Duration:            nf(12000),
			ChargeAtDestination: nf(-19.656),
			Legs:                []RawRouteLeg{{}},
		})
		if !errors.As(err, &nre) {
			t.Fatalf("expected *NoRouteError for negative arrival SoC, got %T (%v)", err, err)
		}
	})

	t.Run("M2 repeated visits A -> B -> A and ID-less stops preserved", func(t *testing.T) {
		stopA1 := RawRouteEndpoint{
			Location:   RawRouteLocation{LocationID: "A", Name: "Stop A"},
			ChargeInfo: RawRouteChargeInfo{ChargingTime: nf(200), ChargePower: nf(100), ChargeAtArrival: nf(30), ChargeAtDeparture: nf(60), ChargeCost: nf(2)},
		}
		stopB := RawRouteEndpoint{
			Location:   RawRouteLocation{LocationID: "", Name: "Nameless Fast", Latitude: nf(40.0), Longitude: nf(-2.0)},
			ChargeInfo: RawRouteChargeInfo{ChargingTime: nf(300), ChargePower: nf(150), ChargeAtArrival: nf(20), ChargeAtDeparture: nf(70), ChargeCost: nf(3)},
		}
		stopA2 := RawRouteEndpoint{
			Location:   RawRouteLocation{LocationID: "A", Name: "Stop A"},
			ChargeInfo: RawRouteChargeInfo{ChargingTime: nf(400), ChargePower: nf(100), ChargeAtArrival: nf(25), ChargeAtDeparture: nf(80), ChargeCost: nf(4)},
		}

		plan, err := NormalizeRoutePlan(madrid, valencia, 10, RawRouteResponse{
			Duration:            nf(20000),
			ChargeAtDestination: nf(15),
			Cost:                nf(9),
			Legs: []RawRouteLeg{
				{Origin: RawRouteEndpoint{}, Destination: stopA1},
				{Origin: stopA1, Destination: stopB},
				{Origin: stopB, Destination: stopA2},
				{Origin: stopA2, Destination: RawRouteEndpoint{}},
			},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plan.ChargingStops) != 3 {
			t.Fatalf("expected 3 charging stops (A1, B, A2), got %d: %+v", len(plan.ChargingStops), plan.ChargingStops)
		}
		if plan.ChargingStops[0].ChargingTimeSeconds != 200 ||
			plan.ChargingStops[1].ChargingTimeSeconds != 300 ||
			plan.ChargingStops[2].ChargingTimeSeconds != 400 {
			t.Fatalf("unexpected stops: %+v", plan.ChargingStops)
		}
	})

	t.Run("null cost and null stop coordinates stay nil instead of 0 or (0,0)", func(t *testing.T) {
		var raw RawRouteResponse
		payload := `{
			"duration": 18000,
			"charge_at_destination": 20,
			"consumed_kwh": 45,
			"cost": null,
			"legs": [{
				"origin": {"location": {"location_id": "O"}, "charge_info": {}},
				"destination": {
					"location": {"location_id": "S1", "name": "Stop No Coords", "latitude": null, "longitude": null},
					"charge_info": {"charging_time": 600, "charge_power": 50, "charge_at_arrival": 15, "charge_at_departure": 75, "price": null, "charge_cost": null}
				}
			}]
		}`
		if err := json.Unmarshal([]byte(payload), &raw); err != nil {
			t.Fatalf("unmarshal failed: %v", err)
		}
		plan, err := NormalizeRoutePlan(madrid, valencia, 10, raw)
		if err != nil {
			t.Fatalf("NormalizeRoutePlan failed: %v", err)
		}
		if plan.CostEUR != nil {
			t.Fatalf("null route cost must stay nil, got %v", *plan.CostEUR)
		}
		if len(plan.ChargingStops) != 1 {
			t.Fatalf("expected 1 charging stop, got %d", len(plan.ChargingStops))
		}
		stop := plan.ChargingStops[0]
		if stop.Coordinates != nil || stop.PriceEURPerKWh != nil || stop.EstimatedCostEUR != nil {
			t.Fatalf("null stop coordinates/price/cost must stay nil, got %+v", stop)
		}
	})

	t.Run("NormalizeStats fails when any expected metric title is missing", func(t *testing.T) {
		partial := []RawStatItem{
			{Title: "Operadores", Count: 100, CountOCPI: 80},
			{Title: "Emplazamientos", Count: 2000, CountOCPI: 1500},
			{Title: "Conectores", Count: 9000, CountOCPI: 7000},
		}
		if _, err := NormalizeStats(partial); err == nil {
			t.Fatalf("expected error when 'Puntos de recarga' is missing")
		}
	})

	t.Run("FlexFloat rejects explicit null instead of fabricating zero", func(t *testing.T) {
		var f FlexFloat
		if err := json.Unmarshal([]byte(`null`), &f); err == nil {
			t.Fatalf("FlexFloat must reject null")
		}
	})
}
