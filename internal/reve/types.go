package reve

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// FlexFloat unmarshals a required JSON number or numeric string into float64.
// Null values are rejected; use NullableFloat when null/omitted values are valid upstream.
type FlexFloat float64

// UnmarshalJSON implements json.Unmarshaler for FlexFloat.
func (f *FlexFloat) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("unexpected null numeric value")
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			return fmt.Errorf("empty numeric string")
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("invalid numeric string %q: %w", s, err)
		}
		*f = FlexFloat(v)
		return nil
	}
	var v float64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("non-finite number")
	}
	*f = FlexFloat(v)
	return nil
}

// NullableFloat distinguishes missing/null/empty-string from explicit 0.
type NullableFloat struct {
	Value float64
	Valid bool
}

// UnmarshalJSON implements json.Unmarshaler for NullableFloat.
func (n *NullableFloat) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		n.Value = 0
		n.Valid = false
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			n.Value = 0
			n.Valid = false
			return nil
		}
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("invalid numeric string %q", s)
		}
		n.Value = v
		n.Valid = true
		return nil
	}
	var v float64
	if err := json.Unmarshal(trimmed, &v); err != nil {
		return err
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("non-finite number")
	}
	n.Value = v
	n.Valid = true
	return nil
}

// Float64Ptr returns a pointer to v (helper for optional numeric request fields).
func Float64Ptr(v float64) *float64 {
	return &v
}

// Point is a WGS84 geographic coordinate pair.
type Point struct {
	Lat float64 `json:"latitude"`
	Lon float64 `json:"longitude"`
}

// BBox is a geographic bounding box (northeast and southwest corners).
type BBox struct {
	LatNE float64 `json:"latitude_ne"`
	LonNE float64 `json:"longitude_ne"`
	LatSW float64 `json:"latitude_sw"`
	LonSW float64 `json:"longitude_sw"`
}

// Pagination mirrors REVE's standard pagination block.
type Pagination struct {
	Page       int  `json:"page"`
	PerPage    int  `json:"per_page"`
	Next       *int `json:"next,omitempty"`
	Prev       *int `json:"prev,omitempty"`
	TotalCount int  `json:"total_count"`
	TotalPages int  `json:"total_pages"`
}

// RawStatItem mirrors one entry of GET /stats.
type RawStatItem struct {
	Title     string `json:"title"`
	Count     int    `json:"count"`
	CountOCPI int    `json:"count_ocpi"`
}

// Stats is the normalized national network summary from REVE.
type Stats struct {
	Operators      int           `json:"operators"`
	OperatorsOCPI  int           `json:"operators_ocpi"`
	Locations      int           `json:"locations"`
	LocationsOCPI  int           `json:"locations_ocpi"`
	Chargers       int           `json:"chargers"`
	ChargersOCPI   int           `json:"chargers_ocpi"`
	Connectors     int           `json:"connectors"`
	ConnectorsOCPI int           `json:"connectors_ocpi"`
	RawItems       []RawStatItem `json:"raw_items,omitempty"`
}

// CPO represents a charge point operator.
type CPO struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Logo       string `json:"logo,omitempty"`
	SourceType string `json:"source_type,omitempty"`
}

// CPOList wraps paginated charge point operators.
type CPOList struct {
	Data       []CPO      `json:"data"`
	Pagination Pagination `json:"pagination"`
}

// CatalogItem represents one entry from connector_types, facilities, or payment_methods.
type CatalogItem struct {
	Code string `json:"code"`
	Name string `json:"name,omitempty"`
}

// RouteDefaults holds REVE's default route planner parameters.
type RouteDefaults struct {
	BatteryCapacity    FlexFloat `json:"battery_capacity"`
	MaxPower           FlexFloat `json:"max_power"`
	Consumption        FlexFloat `json:"consumption"`
	SOCOrigin          FlexFloat `json:"soc_origin"`
	SOCDestination     FlexFloat `json:"soc_destination"`
	SOCMin             FlexFloat `json:"soc_min"`
	SOCMax             FlexFloat `json:"soc_max"`
	ChargingStopRadius FlexFloat `json:"charging_stop_radius_meters"`
}

// RawOwner mirrors location.owner in REVE responses.
type RawOwner struct {
	Name    string `json:"name"`
	Website string `json:"website,omitempty"`
	Logo    string `json:"logo,omitempty"`
	Phone   string `json:"phone,omitempty"`
}

// RawCoordinates mirrors location.coordinates in REVE responses.
type RawCoordinates struct {
	Latitude  NullableFloat `json:"latitude"`
	Longitude NullableFloat `json:"longitude"`
}

// RawOpeningTimes mirrors location.opening_times.
type RawOpeningTimes struct {
	TwentyFourSeven *bool `json:"twentyfourseven"`
}

// RawPriceComponent mirrors one OCPI price component inside a tariff element.
type RawPriceComponent struct {
	Type     string        `json:"type"`
	Price    NullableFloat `json:"price"`
	VAT      NullableFloat `json:"vat"`
	StepSize NullableFloat `json:"step_size"`
}

// RawTariffRestrictions captures OCPI restriction cues on a tariff element.
type RawTariffRestrictions struct {
	StartTime   string   `json:"start_time,omitempty"`
	EndTime     string   `json:"end_time,omitempty"`
	StartDate   string   `json:"start_date,omitempty"`
	EndDate     string   `json:"end_date,omitempty"`
	DayOfWeek   []string `json:"day_of_week,omitempty"`
	MinKWh      *float64 `json:"min_kwh,omitempty"`
	MaxKWh      *float64 `json:"max_kwh,omitempty"`
	MinPower    *float64 `json:"min_power,omitempty"`
	MaxPower    *float64 `json:"max_power,omitempty"`
	Reservation string   `json:"reservation,omitempty"`
}

// RawTariffElement mirrors one element inside a tariff.
type RawTariffElement struct {
	PriceComponents []RawPriceComponent    `json:"price_components"`
	Restrictions    *RawTariffRestrictions `json:"restrictions,omitempty"`
}

// RawTariff mirrors the tariff object inside RawTariffWrapper.
type RawTariff struct {
	ID       string             `json:"id"`
	Currency string             `json:"currency"`
	Elements []RawTariffElement `json:"elements"`
}

// RawTariffWrapper mirrors one entry in connector.tariffs.
type RawTariffWrapper struct {
	Tariff *RawTariff `json:"tariff"`
}

// RawConnector mirrors one connector inside an EVSE.
type RawConnector struct {
	ID               string             `json:"id"`
	Standard         string             `json:"standard"`
	Format           string             `json:"format"`
	MaxElectricPower NullableFloat      `json:"max_electric_power"`
	Tariffs          []RawTariffWrapper `json:"tariffs"`
}

// RawEVSE mirrors one EVSE inside a REVE location.
type RawEVSE struct {
	EVSEID            string         `json:"evse_id"`
	PhysicalReference string         `json:"physical_reference,omitempty"`
	Status            string         `json:"status"`
	StatusUpdatedAt   string         `json:"status_updated_at,omitempty"`
	LastUpdated       string         `json:"last_updated,omitempty"`
	PaymentMethods    []string       `json:"payment_methods,omitempty"`
	Connectors        []RawConnector `json:"connectors"`
}

// RawLocation mirrors one location object from /locations or /locations/{id}.
type RawLocation struct {
	ID           string           `json:"id"`
	Status       string           `json:"status,omitempty"`
	Name         string           `json:"name"`
	Address      string           `json:"address,omitempty"`
	PostalCode   string           `json:"postal_code,omitempty"`
	State        string           `json:"state,omitempty"`
	Country      string           `json:"country,omitempty"`
	Owner        *RawOwner        `json:"owner,omitempty"`
	Coordinates  *RawCoordinates  `json:"coordinates,omitempty"`
	Facilities   []string         `json:"facilities,omitempty"`
	OpeningTimes *RawOpeningTimes `json:"opening_times,omitempty"`
	EVSEs        []RawEVSE        `json:"evses"`
}

// Connector is a normalized charging connector.
type Connector struct {
	ID               string   `json:"id"`
	Standard         string   `json:"standard"`
	Format           string   `json:"format,omitempty"`
	MaxPowerKW       float64  `json:"max_power_kw"`
	EnergyPriceEUR   *float64 `json:"energy_price_eur_kwh,omitempty"`
	EnergyPriceNoVAT *float64 `json:"energy_price_ex_vat_eur_kwh,omitempty"`
	VATPercent       *float64 `json:"vat_percent,omitempty"`
	ConditionalPrice bool     `json:"conditional_price,omitempty"`
}

// EVSE is a normalized charging point within a location.
type EVSE struct {
	EVSEID            string      `json:"evse_id"`
	PhysicalReference string      `json:"physical_reference,omitempty"`
	Status            string      `json:"status"`
	StatusUpdatedAt   string      `json:"status_updated_at,omitempty"`
	LastUpdated       string      `json:"last_updated,omitempty"`
	PaymentMethods    []string    `json:"payment_methods,omitempty"`
	Connectors        []Connector `json:"connectors"`
}

// Location is the normalized EV charging station summary/detail.
type Location struct {
	ID                     string   `json:"id"`
	Status                 string   `json:"status,omitempty"`
	Name                   string   `json:"name"`
	Address                string   `json:"address,omitempty"`
	PostalCode             string   `json:"postal_code,omitempty"`
	State                  string   `json:"state,omitempty"`
	Country                string   `json:"country,omitempty"`
	Operator               string   `json:"operator,omitempty"`
	OperatorWebsite        string   `json:"operator_website,omitempty"`
	OperatorPhone          string   `json:"operator_phone,omitempty"`
	Coordinates            *Point   `json:"coordinates,omitempty"`
	DistanceMeters         *float64 `json:"distance_meters,omitempty"`
	Open24x7               *bool    `json:"open_24x7,omitempty"`
	TotalEVSEs             int      `json:"total_evses"`
	AvailableEVSEs         int      `json:"available_evses"`
	MatchingAvailableEVSEs *int     `json:"matching_available_evses,omitempty"`
	MaxPowerKW             float64  `json:"max_power_kw"`
	ConnectorStandards     []string `json:"connector_standards,omitempty"`
	MinEnergyPriceEUR      *float64 `json:"min_energy_price_eur_kwh,omitempty"`
	ConditionalPrice       bool     `json:"conditional_price,omitempty"`
	PaymentMethods         []string `json:"payment_methods,omitempty"`
	Facilities             []string `json:"facilities,omitempty"`
	LatestStatusUpdate     string   `json:"latest_status_update,omitempty"`
	EVSEs                  []EVSE   `json:"evses"`
}

// MatchCriteria defines optional EVSE-level connector/power filter criteria.
type MatchCriteria struct {
	ConnectorTypes []string
	PowerMinKW     float64
	PowerMaxKW     float64
}

// BoxRequest configures POST /locations over an explicit bounding box.
type BoxRequest struct {
	BBox           BBox
	ConnectorTypes []string
	PowerMinKW     float64
	PowerMaxKW     float64
	CPOIDs         []string
	Facilities     []string
	PaymentMethods []string
	AvailableOnly  bool
	Page           int
	PerPage        int
}

// NearRequest configures a radius search around a center point.
type NearRequest struct {
	Lat            float64
	Lon            float64
	RadiusMeters   float64
	ConnectorTypes []string
	PowerMinKW     float64
	PowerMaxKW     float64
	CPOIDs         []string
	Facilities     []string
	PaymentMethods []string
	AvailableOnly  bool
	Page           int
	PerPage        int
}

// SearchResult wraps normalized locations and honest page-local pagination metadata.
type SearchResult struct {
	Locations       []Location `json:"locations"`
	ReturnedCount   int        `json:"returned_count"`
	PageLocalFilter bool       `json:"page_local_filter"`
	HasMorePages    bool       `json:"has_more_pages"`
	Pagination      Pagination `json:"pagination"`
	BBox            BBox       `json:"bbox"`
	Center          *Point     `json:"center,omitempty"`
	RadiusM         float64    `json:"radius_meters,omitempty"`
}

// RouteRequest configures POST /route_planner.
// Nil numeric pointers use REVE defaults; explicit values (including 0) are preserved and validated.
type RouteRequest struct {
	Origin             Point
	Destination        Point
	Waypoints          []Point
	BatteryCapacityKWh *float64
	MaxPowerKW         *float64
	ConsumptionKWh100  *float64
	SOCOrigin          *float64
	SOCDestination     *float64
	SOCMin             *float64
	SOCMax             *float64
	StopRadiusMeters   *float64
	ConnectorTypes     []string
	PowerMinKW         float64
}

// RawRouteChargeInfo mirrors charge_info in route_planner legs.
type RawRouteChargeInfo struct {
	ChargingTime      NullableFloat `json:"charging_time"`
	ChargePower       NullableFloat `json:"charge_power"`
	ChargeAtArrival   NullableFloat `json:"charge_at_arrival"`
	ChargeAtDeparture NullableFloat `json:"charge_at_departure"`
	Price             NullableFloat `json:"price"`
	ChargeCost        NullableFloat `json:"charge_cost"`
}

// RawRouteLocation mirrors location in route_planner legs.
type RawRouteLocation struct {
	LocationID     string        `json:"location_id"`
	Name           string        `json:"name"`
	Address        string        `json:"address"`
	PostalCode     string        `json:"postal_code"`
	State          string        `json:"state"`
	Latitude       NullableFloat `json:"latitude"`
	Longitude      NullableFloat `json:"longitude"`
	DistanceToStop NullableFloat `json:"distance_to_stop"`
	Owner          *RawOwner     `json:"owner,omitempty"`
}

// RawRouteEndpoint mirrors origin/destination of one route leg.
type RawRouteEndpoint struct {
	Location   RawRouteLocation   `json:"location"`
	ChargeInfo RawRouteChargeInfo `json:"charge_info"`
}

// RawRouteLeg mirrors one leg of POST /route_planner.
type RawRouteLeg struct {
	Origin      RawRouteEndpoint `json:"origin"`
	Destination RawRouteEndpoint `json:"destination"`
	Distance    NullableFloat    `json:"distance,omitempty"`
	Duration    NullableFloat    `json:"duration,omitempty"`
}

// RawRouteResponse mirrors POST /route_planner response.
type RawRouteResponse struct {
	Legs                []RawRouteLeg `json:"legs"`
	Duration            NullableFloat `json:"duration"`
	ChargeAtDestination NullableFloat `json:"charge_at_destination"`
	Consumption         NullableFloat `json:"consumption"`
	ConsumedKWh         NullableFloat `json:"consumed_kwh"`
	Cost                NullableFloat `json:"cost"`
}

// ChargingStop is a normalized intermediate charging stop in a route plan.
type ChargingStop struct {
	LocationID          string   `json:"location_id,omitempty"`
	Name                string   `json:"name,omitempty"`
	Address             string   `json:"address,omitempty"`
	PostalCode          string   `json:"postal_code,omitempty"`
	Operator            string   `json:"operator,omitempty"`
	Coordinates         *Point   `json:"coordinates,omitempty"`
	ChargingTimeSeconds float64  `json:"charging_time_seconds"`
	ChargingTimeMinutes float64  `json:"charging_time_minutes"`
	ChargePowerKW       float64  `json:"charge_power_kw"`
	SOCArrivalPercent   float64  `json:"soc_arrival_percent"`
	SOCDeparturePercent float64  `json:"soc_departure_percent"`
	PriceEURPerKWh      *float64 `json:"price_eur_kwh,omitempty"`
	EstimatedCostEUR    *float64 `json:"estimated_cost_eur,omitempty"`
}

// RoutePlan is the normalized EV route planning result.
type RoutePlan struct {
	Origin                     Point          `json:"origin"`
	Destination                Point          `json:"destination"`
	DurationSeconds            float64        `json:"duration_seconds"`
	DurationMinutes            float64        `json:"duration_minutes"`
	ConsumedKWh                float64        `json:"consumed_kwh"`
	ChargeAtDestinationPercent float64        `json:"charge_at_destination_percent"`
	CostEUR                    *float64       `json:"cost_eur,omitempty"`
	LegsCount                  int            `json:"legs_count"`
	ChargingStops              []ChargingStop `json:"charging_stops"`
}

// ValidationError indicates invalid caller input.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
	}
	return e.Message
}

// NotFoundError indicates a missing location detail resource (HTTP 404).
type NotFoundError struct {
	Resource string
	Message  string
}

func (e *NotFoundError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("%s not found", e.Resource)
}

// NoRouteError indicates REVE could not produce a feasible EV route for the inputs.
type NoRouteError struct {
	Reason string
}

func (e *NoRouteError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("no feasible EV route found: %s", e.Reason)
	}
	return "no feasible EV route found for the requested parameters and filters"
}

// UpstreamError indicates a network, HTTP, or response-contract error.
type UpstreamError struct {
	StatusCode int
	Blocked    bool
	RetryAfter string
	Detail     string
	Err        error
}

func (e *UpstreamError) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("reve upstream HTTP %d: %s", e.StatusCode, e.Detail)
	}
	if e.Err != nil {
		return fmt.Sprintf("reve upstream error: %s: %v", e.Detail, e.Err)
	}
	return fmt.Sprintf("reve upstream error: %s", e.Detail)
}

func (e *UpstreamError) Unwrap() error {
	return e.Err
}
