package reve

import (
	"math"
	"sort"
	"strings"
	"time"
)

// NormalizeStats maps the raw Spanish titles from GET /stats into typed counts.
// Returns an UpstreamError if any of the four expected REVE metrics is missing
// so renamed upstream titles never surface as fabricated zero national counts.
func NormalizeStats(items []RawStatItem) (Stats, error) {
	s := Stats{RawItems: items}
	var hasOperators, hasLocations, hasChargers, hasConnectors bool
	for _, it := range items {
		switch strings.ToLower(strings.TrimSpace(it.Title)) {
		case "operadores":
			s.Operators = it.Count
			s.OperatorsOCPI = it.CountOCPI
			hasOperators = true
		case "emplazamientos":
			s.Locations = it.Count
			s.LocationsOCPI = it.CountOCPI
			hasLocations = true
		case "puntos de recarga":
			s.Chargers = it.Count
			s.ChargersOCPI = it.CountOCPI
			hasChargers = true
		case "conectores":
			s.Connectors = it.Count
			s.ConnectorsOCPI = it.CountOCPI
			hasConnectors = true
		}
	}
	var missing []string
	if !hasOperators {
		missing = append(missing, "operadores")
	}
	if !hasLocations {
		missing = append(missing, "emplazamientos")
	}
	if !hasChargers {
		missing = append(missing, "puntos de recarga")
	}
	if !hasConnectors {
		missing = append(missing, "conectores")
	}
	if len(missing) > 0 {
		return Stats{}, &UpstreamError{
			StatusCode: 200,
			Detail:     "stats response missing expected REVE metrics: " + strings.Join(missing, ", "),
		}
	}
	return s, nil
}

// NormalizeLocation converts a RawLocation into a clean Location summary.
// If center is non-nil, DistanceMeters is computed from valid coordinates.
func NormalizeLocation(raw RawLocation, center *Point) Location {
	return normalizeLocationWithCriteria(raw, center, nil)
}

func normalizeLocationWithCriteria(raw RawLocation, center *Point, criteria *MatchCriteria) Location {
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
	if raw.OpeningTimes != nil && raw.OpeningTimes.TwentyFourSeven != nil {
		v := *raw.OpeningTimes.TwentyFourSeven
		loc.Open24x7 = &v
	}
	if raw.Coordinates != nil && raw.Coordinates.Latitude.Valid && raw.Coordinates.Longitude.Valid {
		lat, lon := raw.Coordinates.Latitude.Value, raw.Coordinates.Longitude.Value
		if ValidatePoint(lat, lon) == nil {
			pt := Point{Lat: lat, Lon: lon}
			loc.Coordinates = &pt
			if center != nil {
				d := HaversineMeters(center.Lat, center.Lon, pt.Lat, pt.Lon)
				loc.DistanceMeters = &d
			}
		}
	}

	standardSet := map[string]bool{}
	paymentSet := map[string]bool{}
	var minPrice *float64
	var minPriceConditional bool
	var latestUpdateRaw string
	var latestUpdateTime time.Time
	hasLatestTime := false
	matchingAvail := 0

	hasCriteria := criteria != nil && (len(criteria.ConnectorTypes) > 0 || criteria.PowerMinKW > 0 || criteria.PowerMaxKW > 0)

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
		isAvail := strings.EqualFold(evse.Status, "AVAILABLE")
		if isAvail {
			loc.AvailableEVSEs++
		}
		if evse.StatusUpdatedAt != "" {
			if parsed, ok := parseTimestamp(evse.StatusUpdatedAt); ok {
				if !hasLatestTime || parsed.After(latestUpdateTime) {
					latestUpdateTime = parsed
					latestUpdateRaw = evse.StatusUpdatedAt
					hasLatestTime = true
				}
			} else if !hasLatestTime && evse.StatusUpdatedAt > latestUpdateRaw {
				latestUpdateRaw = evse.StatusUpdatedAt
			}
		}
		for _, pm := range rawEVSE.PaymentMethods {
			pm = strings.TrimSpace(pm)
			if pm != "" {
				paymentSet[pm] = true
			}
		}

		evseMatchesCriteria := false
		for _, rc := range rawEVSE.Connectors {
			powerKW := 0.0
			if rc.MaxElectricPower.Valid && rc.MaxElectricPower.Value > 0 {
				powerKW = round4(rc.MaxElectricPower.Value / 1000.0)
			}
			if powerKW > loc.MaxPowerKW {
				loc.MaxPowerKW = powerKW
			}
			std := strings.TrimSpace(rc.Standard)
			if std != "" {
				standardSet[std] = true
			}
			if hasCriteria && connectorMatches(std, powerKW, criteria) {
				evseMatchesCriteria = true
			}
			priceWithVAT, priceNoVAT, vatPct, conditional := extractEnergyPrice(rc.Tariffs)
			if priceWithVAT != nil && (minPrice == nil || *priceWithVAT < *minPrice) {
				v := *priceWithVAT
				minPrice = &v
				minPriceConditional = conditional
			}
			evse.Connectors = append(evse.Connectors, Connector{
				ID:               strings.TrimSpace(rc.ID),
				Standard:         std,
				Format:           strings.TrimSpace(rc.Format),
				MaxPowerKW:       powerKW,
				EnergyPriceEUR:   priceWithVAT,
				EnergyPriceNoVAT: priceNoVAT,
				VATPercent:       vatPct,
				ConditionalPrice: conditional,
			})
		}

		if hasCriteria && isAvail && evseMatchesCriteria {
			matchingAvail++
		}

		loc.EVSEs = append(loc.EVSEs, evse)
	}

	loc.TotalEVSEs = len(loc.EVSEs)
	if hasCriteria {
		m := matchingAvail
		loc.MatchingAvailableEVSEs = &m
	}
	loc.MinEnergyPriceEUR = minPrice
	loc.ConditionalPrice = minPriceConditional
	loc.LatestStatusUpdate = latestUpdateRaw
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

func connectorMatches(standard string, powerKW float64, c *MatchCriteria) bool {
	if c == nil {
		return true
	}
	if c.PowerMinKW > 0 && powerKW < c.PowerMinKW {
		return false
	}
	if c.PowerMaxKW > 0 && powerKW > c.PowerMaxKW {
		return false
	}
	if len(c.ConnectorTypes) > 0 {
		matched := false
		for _, want := range c.ConnectorTypes {
			if strings.EqualFold(standard, want) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func parseTimestamp(raw string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func hasNonTrivialRestrictions(r *RawTariffRestrictions) bool {
	if r == nil {
		return false
	}
	if r.StartDate != "" || r.EndDate != "" || r.MinKWh != nil || r.MaxKWh != nil ||
		r.MinPower != nil || r.MaxPower != nil || r.Reservation != "" {
		return true
	}
	if (r.StartTime != "" && r.StartTime != "00:00") || (r.EndTime != "" && r.EndTime != "23:59" && r.EndTime != "24:00") {
		return true
	}
	if len(r.DayOfWeek) > 0 && len(r.DayOfWeek) < 7 {
		return true
	}
	return false
}

func extractEnergyPrice(wrappers []RawTariffWrapper) (withVAT, exVAT, vatPct *float64, conditional bool) {
	var bestWithVAT, bestExVAT, bestVAT *float64
	bestConditional := false
	distinctPrices := map[float64]bool{}

	for _, w := range wrappers {
		if w.Tariff == nil {
			continue
		}
		currency := strings.ToUpper(strings.TrimSpace(w.Tariff.Currency))
		// Never mislabel non-EUR currencies as EUR.
		if currency != "" && currency != "EUR" {
			continue
		}
		for _, el := range w.Tariff.Elements {
			elCond := hasNonTrivialRestrictions(el.Restrictions)
			for _, pc := range el.PriceComponents {
				if !strings.EqualFold(strings.TrimSpace(pc.Type), "ENERGY") {
					continue
				}
				// Missing/null price must never become a €0 free price.
				if !pc.Price.Valid || pc.Price.Value < 0 {
					continue
				}
				base := round4(pc.Price.Value)
				distinctPrices[base] = true

				// OCPI distinguishes unknown VAT (omitted/null) from 0% VAT.
				// Only compute tax-inclusive EUR when VAT is explicitly provided.
				if pc.VAT.Valid && pc.VAT.Value >= 0 {
					vat := round4(pc.VAT.Value)
					total := round4(base * (1.0 + vat/100.0))
					if bestWithVAT == nil || total < *bestWithVAT {
						t, b, v := total, base, vat
						bestWithVAT, bestExVAT, bestVAT = &t, &b, &v
						bestConditional = elCond
					}
				} else if bestWithVAT == nil && (bestExVAT == nil || base < *bestExVAT) {
					b := base
					bestExVAT = &b
					bestConditional = elCond
				}
			}
		}
	}
	if len(distinctPrices) > 1 {
		bestConditional = true
	}
	return bestWithVAT, bestExVAT, bestVAT, bestConditional
}

// NormalizeRoutePlan validates route feasibility and extracts charging stops.
// Adjacent mirrored leg boundary stops are merged once, while repeated visits
// (e.g. A -> B -> A) are preserved intact.
func NormalizeRoutePlan(origin, dest Point, requestedMinDestSOC float64, raw RawRouteResponse) (RoutePlan, error) {
	distinct := HaversineMeters(origin.Lat, origin.Lon, dest.Lat, dest.Lon) > 50.0
	if distinct {
		if len(raw.Legs) == 0 || !raw.Duration.Valid || raw.Duration.Value <= 0 {
			return RoutePlan{}, &NoRouteError{Reason: "upstream returned an empty route (0 legs or 0 duration)"}
		}
		if !raw.ChargeAtDestination.Valid {
			return RoutePlan{}, &UpstreamError{StatusCode: 200, Detail: "route response missing charge_at_destination"}
		}
		arrivalSOC := raw.ChargeAtDestination.Value
		if arrivalSOC < 0 || arrivalSOC < requestedMinDestSOC-1.0 {
			return RoutePlan{}, &NoRouteError{
				Reason: "upstream route is infeasible (arrival SoC below requested minimum)",
			}
		}
	}

	var costEUR *float64
	if raw.Cost.Valid {
		v := round2(raw.Cost.Value)
		costEUR = &v
	}

	plan := RoutePlan{
		Origin:                     origin,
		Destination:                dest,
		DurationSeconds:            round2(raw.Duration.Value),
		DurationMinutes:            round2(raw.Duration.Value / 60.0),
		ConsumedKWh:                round2(raw.ConsumedKWh.Value),
		ChargeAtDestinationPercent: round2(raw.ChargeAtDestination.Value),
		CostEUR:                    costEUR,
		LegsCount:                  len(raw.Legs),
		ChargingStops:              make([]ChargingStop, 0),
	}

	var prevStop *ChargingStop
	for _, leg := range raw.Legs {
		for _, ep := range []RawRouteEndpoint{leg.Origin, leg.Destination} {
			if (!ep.ChargeInfo.ChargingTime.Valid || ep.ChargeInfo.ChargingTime.Value <= 0) &&
				(!ep.ChargeInfo.ChargePower.Valid || ep.ChargeInfo.ChargePower.Value <= 0) {
				continue
			}
			stop := makeChargingStop(ep)
			if prevStop != nil && sameAdjacentStop(*prevStop, stop) {
				continue
			}
			plan.ChargingStops = append(plan.ChargingStops, stop)
			copied := stop
			prevStop = &copied
		}
	}

	return plan, nil
}

func makeChargingStop(ep RawRouteEndpoint) ChargingStop {
	operator := ""
	if ep.Location.Owner != nil {
		operator = strings.TrimSpace(ep.Location.Owner.Name)
	}
	var coords *Point
	if ep.Location.Latitude.Valid && ep.Location.Longitude.Valid &&
		ValidatePoint(ep.Location.Latitude.Value, ep.Location.Longitude.Value) == nil {
		pt := Point{Lat: ep.Location.Latitude.Value, Lon: ep.Location.Longitude.Value}
		coords = &pt
	}
	var priceEUR *float64
	if ep.ChargeInfo.Price.Valid {
		v := round4(ep.ChargeInfo.Price.Value)
		priceEUR = &v
	}
	var estCost *float64
	if ep.ChargeInfo.ChargeCost.Valid {
		v := round2(ep.ChargeInfo.ChargeCost.Value)
		estCost = &v
	}
	return ChargingStop{
		LocationID:          strings.TrimSpace(ep.Location.LocationID),
		Name:                strings.TrimSpace(ep.Location.Name),
		Address:             strings.TrimSpace(ep.Location.Address),
		PostalCode:          strings.TrimSpace(ep.Location.PostalCode),
		Operator:            operator,
		Coordinates:         coords,
		ChargingTimeSeconds: round2(ep.ChargeInfo.ChargingTime.Value),
		ChargingTimeMinutes: round2(ep.ChargeInfo.ChargingTime.Value / 60.0),
		ChargePowerKW:       round2(ep.ChargeInfo.ChargePower.Value),
		SOCArrivalPercent:   round2(ep.ChargeInfo.ChargeAtArrival.Value),
		SOCDeparturePercent: round2(ep.ChargeInfo.ChargeAtDeparture.Value),
		PriceEURPerKWh:      priceEUR,
		EstimatedCostEUR:    estCost,
	}
}

func sameAdjacentStop(a, b ChargingStop) bool {
	samePlace := (a.LocationID != "" && a.LocationID == b.LocationID) ||
		(a.LocationID == "" && b.LocationID == "" &&
			a.Coordinates != nil && b.Coordinates != nil &&
			math.Abs(a.Coordinates.Lat-b.Coordinates.Lat) < 1e-5 &&
			math.Abs(a.Coordinates.Lon-b.Coordinates.Lon) < 1e-5)
	if !samePlace {
		return false
	}
	return math.Abs(a.ChargingTimeSeconds-b.ChargingTimeSeconds) < 0.5 &&
		math.Abs(a.SOCArrivalPercent-b.SOCArrivalPercent) < 0.5 &&
		math.Abs(a.SOCDeparturePercent-b.SOCDeparturePercent) < 0.5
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
