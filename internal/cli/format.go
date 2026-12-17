package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// sanitizeTerminal strips/escapes control characters and ANSI escape sequences
// from untrusted upstream strings before writing to a human terminal.
func sanitizeTerminal(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inCSI := false
	for _, r := range s {
		if inCSI {
			if r >= 0x40 && r <= 0x7E {
				inCSI = false
			}
			continue
		}
		if r == 0x1B {
			inCSI = true
			continue
		}
		if r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}

func writeHumanStats(w io.Writer, s reve.Stats) {
	fmt.Fprintln(w, "REVE Spain EV Charging Network:")
	fmt.Fprintf(w, "  Operators:  %d (%d OCPI live)\n", s.Operators, s.OperatorsOCPI)
	fmt.Fprintf(w, "  Locations:  %d (%d OCPI live)\n", s.Locations, s.LocationsOCPI)
	fmt.Fprintf(w, "  Chargers:   %d (%d OCPI live)\n", s.Chargers, s.ChargersOCPI)
	fmt.Fprintf(w, "  Connectors: %d (%d OCPI live)\n", s.Connectors, s.ConnectorsOCPI)
}

func writeHumanSearch(w io.Writer, res reve.SearchResult) {
	if len(res.Locations) == 0 {
		if res.HasMorePages && res.Pagination.Next != nil {
			fmt.Fprintf(w, "No matching locations on page %d/%d (more upstream pages available: try --page %d or a larger --limit).\n",
				res.Pagination.Page, res.Pagination.TotalPages, *res.Pagination.Next)
			return
		}
		fmt.Fprintln(w, "No charging locations found matching your filters.")
		return
	}
	for _, loc := range res.Locations {
		dist := ""
		if loc.DistanceMeters != nil {
			if *loc.DistanceMeters >= 1000 {
				dist = fmt.Sprintf("  %.2f km", *loc.DistanceMeters/1000.0)
			} else {
				dist = fmt.Sprintf("  %.0f m", *loc.DistanceMeters)
			}
		}
		price := ""
		if loc.MinEnergyPriceEUR != nil {
			cond := ""
			if loc.ConditionalPrice {
				cond = "*"
			}
			price = fmt.Sprintf("  from %.3f EUR/kWh%s", *loc.MinEnergyPriceEUR, cond)
		}
		availLabel := fmt.Sprintf("%d/%d avail", loc.AvailableEVSEs, loc.TotalEVSEs)
		if loc.MatchingAvailableEVSEs != nil {
			availLabel = fmt.Sprintf("%d match-avail (%d/%d site)", *loc.MatchingAvailableEVSEs, loc.AvailableEVSEs, loc.TotalEVSEs)
		}
		fmt.Fprintf(w, "%s  [%s  %.0f kW%s%s]\n",
			sanitizeTerminal(loc.Name), availLabel, loc.MaxPowerKW, price, dist)
		fmt.Fprintf(w, "  ID: %s | Operator: %s | %s %s\n",
			sanitizeTerminal(loc.ID), sanitizeTerminal(loc.Operator), sanitizeTerminal(loc.Address), sanitizeTerminal(loc.PostalCode))
		if len(loc.ConnectorStandards) > 0 {
			fmt.Fprintf(w, "  Connectors: %s", sanitizeTerminal(strings.Join(loc.ConnectorStandards, ", ")))
			if loc.LatestStatusUpdate != "" {
				fmt.Fprintf(w, " | Updated: %s", sanitizeTerminal(loc.LatestStatusUpdate))
			}
			fmt.Fprintln(w)
		}
	}
	note := ""
	if res.PageLocalFilter {
		note = "; filtered/sorted within this upstream page"
	}
	fmt.Fprintf(w, "\nShowing %d matching location(s) (upstream page %d/%d, upstream total %d%s)\n",
		res.ReturnedCount, res.Pagination.Page, res.Pagination.TotalPages, res.Pagination.TotalCount, note)
}

func writeHumanLocation(w io.Writer, loc reve.Location) {
	fmt.Fprintf(w, "%s (%s)\n", sanitizeTerminal(loc.Name), sanitizeTerminal(loc.ID))
	fmt.Fprintf(w, "Operator: %s", sanitizeTerminal(loc.Operator))
	if loc.OperatorPhone != "" {
		fmt.Fprintf(w, " | Tel: %s", sanitizeTerminal(loc.OperatorPhone))
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Address:  %s, %s %s\n", sanitizeTerminal(loc.Address), sanitizeTerminal(loc.PostalCode), sanitizeTerminal(loc.Country))
	if loc.Coordinates != nil {
		fmt.Fprintf(w, "Coords:   %.6f, %.6f\n", loc.Coordinates.Lat, loc.Coordinates.Lon)
	}
	hours := "unknown (check operator)"
	if loc.Open24x7 != nil {
		if *loc.Open24x7 {
			hours = "24/7"
		} else {
			hours = "scheduled (not 24/7)"
		}
	}
	fmt.Fprintf(w, "Status:   %d/%d available | Max %.0f kW | Hours: %s\n",
		loc.AvailableEVSEs, loc.TotalEVSEs, loc.MaxPowerKW, hours)
	if loc.MinEnergyPriceEUR != nil {
		cond := ""
		if loc.ConditionalPrice {
			cond = " (time/condition-restricted lower bound)"
		}
		fmt.Fprintf(w, "Price:    from %.3f EUR/kWh incl. VAT%s\n", *loc.MinEnergyPriceEUR, cond)
	}
	if len(loc.PaymentMethods) > 0 {
		fmt.Fprintf(w, "Payments: %s\n", sanitizeTerminal(strings.Join(loc.PaymentMethods, ", ")))
	}
	if len(loc.EVSEs) > 0 {
		fmt.Fprintln(w, "\nEVSEs:")
		for _, e := range loc.EVSEs {
			conns := make([]string, 0, len(e.Connectors))
			for _, c := range e.Connectors {
				entry := fmt.Sprintf("%s %.0fkW", sanitizeTerminal(c.Standard), c.MaxPowerKW)
				if c.EnergyPriceEUR != nil {
					entry += fmt.Sprintf(" (from %.3f EUR/kWh)", *c.EnergyPriceEUR)
				} else if c.EnergyPriceNoVAT != nil {
					entry += fmt.Sprintf(" (from %.3f EUR/kWh ex-VAT)", *c.EnergyPriceNoVAT)
				}
				conns = append(conns, entry)
			}
			fmt.Fprintf(w, "  %-18s [%-11s] %s", sanitizeTerminal(e.EVSEID), sanitizeTerminal(e.Status), strings.Join(conns, ", "))
			if e.StatusUpdatedAt != "" {
				fmt.Fprintf(w, "  @ %s", sanitizeTerminal(e.StatusUpdatedAt))
			}
			fmt.Fprintln(w)
		}
	}
}

func writeHumanRoute(w io.Writer, plan reve.RoutePlan) {
	hours := int(plan.DurationMinutes) / 60
	mins := int(plan.DurationMinutes) % 60
	costStr := "n/a"
	if plan.CostEUR != nil {
		costStr = fmt.Sprintf("%.2f EUR", *plan.CostEUR)
	}
	fmt.Fprintf(w, "EV Route: (%.4f, %.4f) -> (%.4f, %.4f)\n",
		plan.Origin.Lat, plan.Origin.Lon, plan.Destination.Lat, plan.Destination.Lon)
	fmt.Fprintf(w, "Duration: %dh %02dm | Consumed: %.2f kWh | Arrival SoC: %.1f%% | Est. cost: %s\n",
		hours, mins, plan.ConsumedKWh, plan.ChargeAtDestinationPercent, costStr)
	if len(plan.ChargingStops) == 0 {
		fmt.Fprintln(w, "Charging stops: none required (direct leg feasible)")
		return
	}
	fmt.Fprintf(w, "\nCharging stops (%d):\n", len(plan.ChargingStops))
	for i, s := range plan.ChargingStops {
		priceStr := "n/a"
		if s.PriceEURPerKWh != nil {
			priceStr = fmt.Sprintf("%.3f EUR/kWh", *s.PriceEURPerKWh)
		}
		stopCostStr := "n/a"
		if s.EstimatedCostEUR != nil {
			stopCostStr = fmt.Sprintf("%.2f EUR", *s.EstimatedCostEUR)
		}
		fmt.Fprintf(w, "  %d. %s (%s)\n", i+1, sanitizeTerminal(s.Name), sanitizeTerminal(s.Operator))
		fmt.Fprintf(w, "     ID: %s | %s %s\n", sanitizeTerminal(s.LocationID), sanitizeTerminal(s.Address), sanitizeTerminal(s.PostalCode))
		fmt.Fprintf(w, "     Charge: %.1f%% -> %.1f%% (%.1f min @ %.0f kW, %s, est. %s)\n",
			s.SOCArrivalPercent, s.SOCDeparturePercent, s.ChargingTimeMinutes, s.ChargePowerKW, priceStr, stopCostStr)
	}
}

func writeHumanCPOs(w io.Writer, list reve.CPOList) {
	for _, c := range list.Data {
		fmt.Fprintf(w, "%-36s  %-8s  %s\n", sanitizeTerminal(c.ID), sanitizeTerminal(c.SourceType), sanitizeTerminal(c.Name))
	}
	fmt.Fprintf(w, "\nPage %d/%d (total %d operators)\n",
		list.Pagination.Page, list.Pagination.TotalPages, list.Pagination.TotalCount)
}

func writeHumanCatalog(w io.Writer, items []reve.CatalogItem) {
	for _, it := range items {
		if it.Name != "" {
			fmt.Fprintf(w, "%-28s  %s\n", sanitizeTerminal(it.Code), sanitizeTerminal(it.Name))
		} else {
			fmt.Fprintln(w, sanitizeTerminal(it.Code))
		}
	}
}

func writeHumanRouteDefaults(w io.Writer, d reve.RouteDefaults) {
	fmt.Fprintln(w, "REVE Route Planner Defaults:")
	fmt.Fprintf(w, "  Battery capacity:    %.0f kWh\n", float64(d.BatteryCapacity))
	fmt.Fprintf(w, "  Max charge power:    %.0f kW\n", float64(d.MaxPower))
	fmt.Fprintf(w, "  Consumption:         %.0f kWh/100km\n", float64(d.Consumption))
	fmt.Fprintf(w, "  Origin SoC:          %.0f%%\n", float64(d.SOCOrigin))
	fmt.Fprintf(w, "  Destination SoC:     %.0f%%\n", float64(d.SOCDestination))
	fmt.Fprintf(w, "  Stop SoC range:      %.0f%% - %.0f%%\n", float64(d.SOCMin), float64(d.SOCMax))
	fmt.Fprintf(w, "  Stop search radius:  %.0f m\n", float64(d.ChargingStopRadius))
}
