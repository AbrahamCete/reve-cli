package reve

import (
	"math"
	"sort"
	"strings"
)

// NormalizeStats maps the raw Spanish titles from GET /stats into typed counts.
func NormalizeStats(items []RawStatItem) Stats {
	s := Stats{RawItems: items}
	for _, it := range items {
		switch strings.ToLower(strings.TrimSpace(it.Title)) {
		case "operadores":
			s.Operators = it.Count
			s.OperatorsOCPI = it.CountOCPI
		case "emplazamientos":
			s.Locations = it.Count
			s.LocationsOCPI = it.CountOCPI
		case "puntos de recarga":
			s.Chargers = it.Count
			s.ChargersOCPI = it.CountOCPI
		case "conectores":
			s.Connectors = it.Count
			s.ConnectorsOCPI = it.CountOCPI
		}
	}
	return s
}

// NormalizeLocation converts a RawLocation into a clean Location summary.
// If center is non-nil, DistanceMeters is populated using Haversine.
func NormalizeLocation(raw RawLocation, center *Point) Location {
	loc := Location{
		ID:         strings.TrimSpace(raw.ID),
		Status:     strings.TrimSpace(raw.Status),
		Name:       strings.TrimSpace(raw.Name),
		Address:    strings.TrimSpace(raw.Address),
		PostalCode: strings.TrimSpace(raw.PostalCode),
		State:      strings.TrimSpace(raw.State),
		Country:    strings.TrimSpace(raw.Country),
		Facilities: raw.Facilities,
		EVSEs:      make([]EVSE, 0, len(raw.EVSEs)),
	}
	if raw.Owner != nil {
		loc.Operator = strings.TrimSpace(raw.Owner.Name)
		loc.OperatorWebsite = strings.TrimSpace(raw.Owner.Website)
		loc.OperatorPhone = strings.TrimSpace(raw.Owner.Phone)
	}
	if raw.OpeningTimes != nil {
		loc.Open24x7 = raw.OpeningTimes.TwentyFourSeven
	}
	if raw.Coordinates != nil && (raw.Coordinates.Latitude != 0 || raw.Coordinates.Longitude != 0) {
		pt := Point{Lat: float64(raw.Coordinates.Latitude), Lon: float64(raw.Coordinates.Longitude)}
		loc.Coordinates = &pt
		if center != nil {
			d := math.Round(HaversineMeters(center.Lat, center.Lon, pt.Lat, pt.Lon))
			loc.DistanceMeters = &d
		}
	}

	standardSet := map[string]bool{}
	paymentSet := map[string]bool{}
	var minPrice *float64
	latestUpdate := ""

	for _, rawEVSE := range raw.EVSEs {
		evse := EVSE{
			EVSEID:            strings.TrimSpace(rawEVSE.EVSEID),
			PhysicalReference: strings.TrimSpace(rawEVSE.PhysicalReference),
			Status:            strings.TrimSpace(rawEVSE.Status),
			StatusUpdatedAt:   strings.TrimSpace(rawEVSE.StatusUpdatedAt),
			LastUpdated:       strings.TrimSpace(rawEVSE.LastUpdated),
			PaymentMethods:    rawEVSE.PaymentMethods,
			Connectors:        make([]Connector, 0, len(rawEVSE.Connectors)),
		}
		if strings.EqualFold(evse.Status, "AVAILABLE") {
			loc.AvailableEVSEs++
		}
		if evse.StatusUpdatedAt > latestUpdate {
			latestUpdate = evse.StatusUpdatedAt
		}
		for _, pm := range rawEVSE.PaymentMethods {
			pm = strings.TrimSpace(pm)
			if pm != "" {
				paymentSet[pm] = true
			}
		}

		for _, rc := range rawEVSE.Connectors {
			powerKW := round4(float64(rc.MaxElectricPower) / 1000.0)
			if powerKW > loc.MaxPowerKW {
				loc.MaxPowerKW = powerKW
			}
			std := strings.TrimSpace(rc.Standard)
			if std != "" {
				standardSet[std] = true
			}
			priceWithVAT, priceNoVAT, vatPct := extractEnergyPrice(rc.Tariffs)
			if priceWithVAT != nil && (minPrice == nil || *priceWithVAT < *minPrice) {
				v := *priceWithVAT
				minPrice = &v
			}
			evse.Connectors = append(evse.Connectors, Connector{
				ID:               strings.TrimSpace(rc.ID),
				Standard:         std,
				Format:           strings.TrimSpace(rc.Format),
				MaxPowerKW:       powerKW,
				EnergyPriceEUR:   priceWithVAT,
				EnergyPriceNoVAT: priceNoVAT,
				VATPercent:       vatPct,
			})
		}

		loc.EVSEs = append(loc.EVSEs, evse)
	}

	loc.TotalEVSEs = len(loc.EVSEs)
	loc.MinEnergyPriceEUR = minPrice
	loc.LatestStatusUpdate = latestUpdate
	loc.ConnectorStandards = sortedKeys(standardSet)
	loc.PaymentMethods = sortedKeys(paymentSet)
	if loc.Status == "" && loc.TotalEVSEs > 0 {
		if loc.AvailableEVSEs > 0 {
			loc.Status = "AVAILABLE"
		} else {
			loc.Status = loc.EVSEs[0].Status
		}
	}
	return loc
}

func extractEnergyPrice(wrappers []RawTariffWrapper) (withVAT, exVAT, vatPct *float64) {
	var bestWithVAT, bestExVAT, bestVAT *float64
	for _, w := range wrappers {
		if w.Tariff == nil {
			continue
		}
		for _, el := range w.Tariff.Elements {
			for _, pc := range el.PriceComponents {
				if !strings.EqualFold(strings.TrimSpace(pc.Type), "ENERGY") {
					continue
				}
				base := float64(pc.Price)
				vat := float64(pc.VAT)
				total := round4(base * (1.0 + vat/100.0))
				if bestWithVAT == nil || total < *bestWithVAT {
					t, b, v := total, round4(base), round4(vat)
					bestWithVAT, bestExVAT, bestVAT = &t, &b, &v
				}
			}
		}
	}
	return bestWithVAT, bestExVAT, bestVAT
}

// NormalizeRoutePlan extracts summary metrics and deduplicated charging stops.
func NormalizeRoutePlan(origin, dest Point, raw RawRouteResponse) RoutePlan {
	plan := RoutePlan{
		Origin:                     origin,
		Destination:                dest,
		DurationSeconds:            round2(float64(raw.Duration)),
		DurationMinutes:            round2(float64(raw.Duration) / 60.0),
		ConsumedKWh:                round2(float64(raw.ConsumedKWh)),
		ChargeAtDestinationPercent: round2(float64(raw.ChargeAtDestination)),
		CostEUR:                    round2(float64(raw.Cost)),
		LegsCount:                  len(raw.Legs),
		ChargingStops:              make([]ChargingStop, 0),
	}

	seen := map[string]bool{}
	for _, leg := range raw.Legs {
		for _, ep := range []RawRouteEndpoint{leg.Origin, leg.Destination} {
			id := strings.TrimSpace(ep.Location.LocationID)
			if id == "" || seen[id] {
				continue
			}
			if ep.ChargeInfo.ChargingTime <= 0 && ep.ChargeInfo.ChargePower <= 0 {
				continue
			}
			seen[id] = true
			operator := ""
			if ep.Location.Owner != nil {
				operator = strings.TrimSpace(ep.Location.Owner.Name)
			}
			plan.ChargingStops = append(plan.ChargingStops, ChargingStop{
				LocationID: id,
				Name:       strings.TrimSpace(ep.Location.Name),
				Address:    strings.TrimSpace(ep.Location.Address),
				PostalCode: strings.TrimSpace(ep.Location.PostalCode),
				Operator:   operator,
				Coordinates: Point{
					Lat: float64(ep.Location.Latitude),
					Lon: float64(ep.Location.Longitude),
				},
				ChargingTimeSeconds: round2(float64(ep.ChargeInfo.ChargingTime)),
				ChargingTimeMinutes: round2(float64(ep.ChargeInfo.ChargingTime) / 60.0),
				ChargePowerKW:       round2(float64(ep.ChargeInfo.ChargePower)),
				SOCArrivalPercent:   round2(float64(ep.ChargeInfo.ChargeAtArrival)),
				SOCDeparturePercent: round2(float64(ep.ChargeInfo.ChargeAtDeparture)),
				PriceEURPerKWh:      round4(float64(ep.ChargeInfo.Price)),
				EstimatedCostEUR:    round2(float64(ep.ChargeInfo.ChargeCost)),
			})
		}
	}

	return plan
}

func sortedKeys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
