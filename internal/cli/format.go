package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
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
			price = fmt.Sprintf("  from %.3f EUR/kWh", *loc.MinEnergyPriceEUR)
		}
		fmt.Fprintf(w, "%s  [%d/%d avail  %.0f kW%s%s]\n",
			loc.Name, loc.AvailableEVSEs, loc.TotalEVSEs, loc.MaxPowerKW, price, dist)
		fmt.Fprintf(w, "  ID: %s | Operator: %s | %s %s\n",
			loc.ID, loc.Operator, loc.Address, loc.PostalCode)
		if len(loc.ConnectorStandards) > 0 {
			fmt.Fprintf(w, "  Connectors: %s", strings.Join(loc.ConnectorStandards, ", "))
			if loc.LatestStatusUpdate != "" {
				fmt.Fprintf(w, " | Updated: %s", loc.LatestStatusUpdate)
			}
			fmt.Fprintln(w)
		}
	}
	fmt.Fprintf(w, "\nShowing %d location(s) (page %d/%d, total %d)\n",
		len(res.Locations), res.Pagination.Page, res.Pagination.TotalPages, res.Pagination.TotalCount)
}

func writeHumanLocation(w io.Writer, loc reve.Location) {
	fmt.Fprintf(w, "%s (%s)\n", loc.Name, loc.ID)
	fmt.Fprintf(w, "Operator: %s", loc.Operator)
	if loc.OperatorPhone != "" {
		fmt.Fprintf(w, " | Tel: %s", loc.OperatorPhone)
	}
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Address:  %s, %s %s\n", loc.Address, loc.PostalCode, loc.Country)
	if loc.Coordinates != nil {
		fmt.Fprintf(w, "Coords:   %.6f, %.6f\n", loc.Coordinates.Lat, loc.Coordinates.Lon)
	}
	hours := "check operator"
	if loc.Open24x7 {
		hours = "24/7"
	}
	fmt.Fprintf(w, "Status:   %d/%d available | Max %.0f kW | Hours: %s\n",
		loc.AvailableEVSEs, loc.TotalEVSEs, loc.MaxPowerKW, hours)
	if loc.MinEnergyPriceEUR != nil {
		fmt.Fprintf(w, "Price:    from %.3f EUR/kWh (incl. VAT)\n", *loc.MinEnergyPriceEUR)
	}
	if len(loc.PaymentMethods) > 0 {
		fmt.Fprintf(w, "Payments: %s\n", strings.Join(loc.PaymentMethods, ", "))
	}
	if len(loc.EVSEs) > 0 {
		fmt.Fprintln(w, "\nEVSEs:")
		for _, e := range loc.EVSEs {
			conns := make([]string, 0, len(e.Connectors))
			for _, c := range e.Connectors {
				entry := fmt.Sprintf("%s %.0fkW", c.Standard, c.MaxPowerKW)
				if c.EnergyPriceEUR != nil {
					entry += fmt.Sprintf(" (%.3f EUR/kWh)", *c.EnergyPriceEUR)
				}
				conns = append(conns, entry)
			}
			fmt.Fprintf(w, "  %-18s [%-11s] %s", e.EVSEID, e.Status, strings.Join(conns, ", "))
			if e.StatusUpdatedAt != "" {
				fmt.Fprintf(w, "  @ %s", e.StatusUpdatedAt)
			}
			fmt.Fprintln(w)
		}
	}
}

func writeHumanRoute(w io.Writer, plan reve.RoutePlan) {
	hours := int(plan.DurationMinutes) / 60
	mins := int(plan.DurationMinutes) % 60
	fmt.Fprintf(w, "EV Route: (%.4f, %.4f) -> (%.4f, %.4f)\n",
		plan.Origin.Lat, plan.Origin.Lon, plan.Destination.Lat, plan.Destination.Lon)
	fmt.Fprintf(w, "Duration: %dh %02dm | Consumed: %.2f kWh | Arrival SoC: %.1f%% | Est. cost: %.2f EUR\n",
		hours, mins, plan.ConsumedKWh, plan.ChargeAtDestinationPercent, plan.CostEUR)
	if len(plan.ChargingStops) == 0 {
		fmt.Fprintln(w, "Charging stops: none required")
		return
	}
	fmt.Fprintf(w, "\nCharging stops (%d):\n", len(plan.ChargingStops))
	for i, s := range plan.ChargingStops {
		fmt.Fprintf(w, "  %d. %s (%s)\n", i+1, s.Name, s.Operator)
		fmt.Fprintf(w, "     ID: %s | %s %s\n", s.LocationID, s.Address, s.PostalCode)
		fmt.Fprintf(w, "     Charge: %.1f%% -> %.1f%% (%.1f min @ %.0f kW, %.3f EUR/kWh, est. %.2f EUR)\n",
			s.SOCArrivalPercent, s.SOCDeparturePercent, s.ChargingTimeMinutes, s.ChargePowerKW, s.PriceEURPerKWh, s.EstimatedCostEUR)
	}
}

func writeHumanCPOs(w io.Writer, list reve.CPOList) {
	for _, c := range list.Data {
		fmt.Fprintf(w, "%-36s  %-8s  %s\n", c.ID, c.SourceType, c.Name)
	}
	fmt.Fprintf(w, "\nPage %d/%d (total %d operators)\n",
		list.Pagination.Page, list.Pagination.TotalPages, list.Pagination.TotalCount)
}

func writeHumanCatalog(w io.Writer, items []reve.CatalogItem) {
	for _, it := range items {
		if it.Name != "" {
			fmt.Fprintf(w, "%-28s  %s\n", it.Code, it.Name)
		} else {
			fmt.Fprintln(w, it.Code)
		}
	}
}
