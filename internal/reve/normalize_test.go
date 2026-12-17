package reve

import (
	"math"
	"testing"
)

func TestBoundingBoxAndHaversine(t *testing.T) {
	t.Run("bbox around Madrid Puerta del Sol", func(t *testing.T) {
		box, err := BoundingBox(40.4168, -3.7038, 3000)
		if err != nil {
			t.Fatalf("BoundingBox failed: %v", err)
		}
		if box.LatNE <= 40.4168 || box.LatSW >= 40.4168 || box.LonNE <= -3.7038 || box.LonSW >= -3.7038 {
			t.Fatalf("unexpected bbox: %+v", box)
		}
		// Distance from center to north edge should be ~3000m.
		dNorth := HaversineMeters(40.4168, -3.7038, box.LatNE, -3.7038)
		if math.Abs(dNorth-3000) > 50 {
			t.Fatalf("north edge distance = %.1fm, want ~3000m", dNorth)
		}
	})

	t.Run("invalid coordinates or radius rejected", func(t *testing.T) {
		for _, tc := range []struct {
			lat, lon, radius float64
		}{
			{95, -3.7, 1000},
			{40.4, -200, 1000},
			{40.4, -3.7, 0},
			{40.4, -3.7, -500},
			{40.4, -3.7, 300000},
		} {
			if _, err := BoundingBox(tc.lat, tc.lon, tc.radius); err == nil {
				t.Fatalf("expected error for (%v, %v, %v)", tc.lat, tc.lon, tc.radius)
			}
		}
	})

	t.Run("connector alias normalization", func(t *testing.T) {
		tests := []struct {
			in   string
			want string
		}{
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

func TestNormalizeLocation(t *testing.T) {
	raw := RawLocation{
		ID:         "00262546-1919-438c-b762-3872b4dec68b",
		Status:     "AVAILABLE",
		Name:       "Calle de Bueso de Pineda 29",
		Address:    "Calle de Bueso Pineda, 29",
		PostalCode: "28043",
		Country:    "ESP",
		Owner:      &RawOwner{Name: "TotalEnergies", Phone: "917220840"},
		Coordinates: &RawCoordinates{
			Latitude:  40.454086,
			Longitude: -3.6553097,
		},
		OpeningTimes: &RawOpeningTimes{TwentyFourSeven: true},
		EVSEs: []RawEVSE{
			{
				EVSEID:          "ES*TCB*E000278",
				Status:          "OUTOFORDER",
				StatusUpdatedAt: "2026-12-17T07:49:59.160Z",
				Connectors: []RawConnector{
					{
						ID:               "c1",
						Standard:         "IEC_62196_T2_COMBO",
						Format:           "CABLE",
						MaxElectricPower: 150000,
						Tariffs: []RawTariffWrapper{
							{
								Tariff: &RawTariff{
									Currency: "EUR",
									Elements: []RawTariffElement{
										{
											PriceComponents: []RawPriceComponent{
												{Type: "ENERGY", Price: 0.50, VAT: 21.0},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			{
				EVSEID:          "ES*TCB*E000279",
				Status:          "AVAILABLE",
				StatusUpdatedAt: "2026-12-17T09:48:43.545Z",
				PaymentMethods:  []string{"Pago con tarjeta de crédito", "Lector RFID"},
				Connectors: []RawConnector{
					{ID: "c2", Standard: "IEC_62196_T2_COMBO", Format: "CABLE", MaxElectricPower: 50000},
				},
			},
		},
	}

	loc := NormalizeLocation(raw, &Point{Lat: 40.4168, Lon: -3.7038})
	if loc.TotalEVSEs != 2 || loc.AvailableEVSEs != 1 {
		t.Fatalf("EVSE counts = (%d/%d), want (1/2)", loc.AvailableEVSEs, loc.TotalEVSEs)
	}
	if loc.MaxPowerKW != 150 {
		t.Fatalf("MaxPowerKW = %v, want 150", loc.MaxPowerKW)
	}
	if loc.MinEnergyPriceEUR == nil || math.Abs(*loc.MinEnergyPriceEUR-0.605) > 0.001 {
		t.Fatalf("MinEnergyPriceEUR (with 21%% VAT) = %v, want 0.605", loc.MinEnergyPriceEUR)
	}
	if loc.LatestStatusUpdate != "2026-12-17T09:48:43.545Z" {
		t.Fatalf("LatestStatusUpdate = %q", loc.LatestStatusUpdate)
	}
	if loc.DistanceMeters == nil || *loc.DistanceMeters < 5000 || *loc.DistanceMeters > 6500 {
		t.Fatalf("DistanceMeters = %v, want ~5800m", loc.DistanceMeters)
	}
	if !loc.Open24x7 {
		t.Fatalf("expected Open24x7=true")
	}
}
