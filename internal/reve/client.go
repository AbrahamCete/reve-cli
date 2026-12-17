package reve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is REVE's public keyless API host.
	DefaultBaseURL = "https://www.mapareve.es/api/public/v1"

	// DefaultTimeout bounds ordinary HTTP lookups.
	DefaultTimeout = 20 * time.Second

	// DefaultRouteTimeout bounds POST /route_planner calls, which take ~5-15s.
	DefaultRouteTimeout = 45 * time.Second

	// DefaultRetryDelay is the pause before a single retry on transient 5xx/network errors.
	DefaultRetryDelay = 500 * time.Millisecond

	// DefaultUserAgent identifies this CLI honestly without spoofing browsers.
	DefaultUserAgent = "reve-cli/0.1.0 (+https://github.com/AbrahamCete/reve-cli)"

	maxResponseBytes = 8 << 20 // 8 MiB safety cap
)

// Client queries Spain's official REVE EV charging network.
type Client struct {
	baseURL    string
	httpClient *http.Client
	userAgent  string
	apiKey     string
	retryDelay time.Duration
}

// ClientOption customizes a Client.
type ClientOption func(*Client)

// WithBaseURL overrides the upstream base URL.
func WithBaseURL(baseURL string) ClientOption {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient supplies a custom HTTP client.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

// WithAPIKey sets an optional x-api-key header (for external API usage).
func WithAPIKey(key string) ClientOption {
	return func(c *Client) {
		c.apiKey = strings.TrimSpace(key)
	}
}

// WithRetryDelay configures the backoff before the single transient retry.
func WithRetryDelay(d time.Duration) ClientOption {
	return func(c *Client) {
		if d >= 0 {
			c.retryDelay = d
		}
	}
}

// NewClient constructs a Client with safe defaults.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		httpClient: &http.Client{
			Timeout: DefaultTimeout,
		},
		userAgent:  DefaultUserAgent,
		retryDelay: DefaultRetryDelay,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Stats returns national counts of operators, locations, chargers, and connectors.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var raw []RawStatItem
	if err := c.doJSON(ctx, http.MethodGet, "/stats", nil, &raw); err != nil {
		return Stats{}, err
	}
	return NormalizeStats(raw), nil
}

// Operators returns a paginated list of charge point operators (CPOs).
func (c *Client) Operators(ctx context.Context, page, perPage int) (CPOList, error) {
	if page <= 0 {
		page = 1
	}
	if perPage <= 0 {
		perPage = 20
	}
	if perPage > 100 {
		return CPOList{}, &ValidationError{Field: "per_page", Message: "must be <= 100"}
	}
	var out CPOList
	path := fmt.Sprintf("/cpos?page=%d&per_page=%d", page, perPage)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return CPOList{}, err
	}
	return out, nil
}

// ConnectorTypes returns the official list of supported connector standard codes.
func (c *Client) ConnectorTypes(ctx context.Context) ([]CatalogItem, error) {
	var out []CatalogItem
	if err := c.doJSON(ctx, http.MethodGet, "/connector_types", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Facilities returns the catalog of nearby amenities (CAFE, HOTEL, PARKING_LOT, etc.).
func (c *Client) Facilities(ctx context.Context) ([]CatalogItem, error) {
	var out []CatalogItem
	if err := c.doJSON(ctx, http.MethodGet, "/facilities", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// PaymentMethods returns the catalog of supported payment methods.
func (c *Client) PaymentMethods(ctx context.Context) ([]CatalogItem, error) {
	var out []CatalogItem
	if err := c.doJSON(ctx, http.MethodGet, "/payment_methods", nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// RouteDefaults returns REVE's default route planner vehicle parameters.
func (c *Client) RouteDefaults(ctx context.Context) (RouteDefaults, error) {
	var out RouteDefaults
	if err := c.doJSON(ctx, http.MethodGet, "/route_planner/parameters", nil, &out); err != nil {
		return RouteDefaults{}, err
	}
	return out, nil
}

// SearchBox searches charging locations inside an explicit bounding box.
func (c *Client) SearchBox(ctx context.Context, req BoxRequest) (SearchResult, error) {
	return c.searchLocations(ctx, req, nil, 0)
}

// SearchNear searches charging locations within a radius around (Lat, Lon) and sorts by distance.
func (c *Client) SearchNear(ctx context.Context, req NearRequest) (SearchResult, error) {
	box, err := BoundingBox(req.Lat, req.Lon, req.RadiusMeters)
	if err != nil {
		return SearchResult{}, err
	}
	center := Point{Lat: req.Lat, Lon: req.Lon}
	return c.searchLocations(ctx, BoxRequest{
		BBox:           box,
		ConnectorTypes: req.ConnectorTypes,
		PowerMinKW:     req.PowerMinKW,
		PowerMaxKW:     req.PowerMaxKW,
		CPOIDs:         req.CPOIDs,
		Facilities:     req.Facilities,
		PaymentMethods: req.PaymentMethods,
		AvailableOnly:  req.AvailableOnly,
		Page:           req.Page,
		PerPage:        req.PerPage,
	}, &center, req.RadiusMeters)
}

func (c *Client) searchLocations(ctx context.Context, req BoxRequest, center *Point, radiusM float64) (SearchResult, error) {
	if err := ValidatePoint(req.BBox.LatNE, req.BBox.LonNE); err != nil {
		return SearchResult{}, err
	}
	if err := ValidatePoint(req.BBox.LatSW, req.BBox.LonSW); err != nil {
		return SearchResult{}, err
	}
	if req.BBox.LatNE <= req.BBox.LatSW || req.BBox.LonNE <= req.BBox.LonSW {
		return SearchResult{}, &ValidationError{Field: "bbox", Message: "northeast corner must be north and east of southwest corner"}
	}
	page := req.Page
	if page <= 0 {
		page = 1
	}
	perPage := req.PerPage
	if perPage <= 0 {
		perPage = 20
	}
	if perPage > 100 {
		return SearchResult{}, &ValidationError{Field: "per_page", Message: "must be <= 100"}
	}

	payload := map[string]any{
		"latitude_ne":  req.BBox.LatNE,
		"longitude_ne": req.BBox.LonNE,
		"latitude_sw":  req.BBox.LatSW,
		"longitude_sw": req.BBox.LonSW,
	}
	if len(req.ConnectorTypes) > 0 {
		norm := make([]string, 0, len(req.ConnectorTypes))
		for _, ct := range req.ConnectorTypes {
			if n := NormalizeConnectorCode(ct); n != "" {
				norm = append(norm, n)
			}
		}
		if len(norm) > 0 {
			payload["connector_types"] = norm
		}
	}
	if req.PowerMinKW > 0 {
		payload["power_min"] = req.PowerMinKW
	}
	if req.PowerMaxKW > 0 {
		payload["power_max"] = req.PowerMaxKW
	}
	if len(req.CPOIDs) > 0 {
		payload["cpo_ids"] = req.CPOIDs
	}
	if len(req.Facilities) > 0 {
		payload["facilities"] = req.Facilities
	}
	if len(req.PaymentMethods) > 0 {
		payload["payment_methods"] = req.PaymentMethods
	}

	var raw struct {
		Data       []RawLocation `json:"data"`
		Pagination Pagination    `json:"pagination"`
	}
	path := fmt.Sprintf("/locations?page=%d&per_page=%d", page, perPage)
	if err := c.doJSON(ctx, http.MethodPost, path, payload, &raw); err != nil {
		return SearchResult{}, err
	}

	locations := make([]Location, 0, len(raw.Data))
	for _, rloc := range raw.Data {
		loc := NormalizeLocation(rloc, center)
		if req.AvailableOnly && loc.AvailableEVSEs == 0 {
			continue
		}
		if center != nil && radiusM > 0 && loc.DistanceMeters != nil && *loc.DistanceMeters > radiusM*1.15 {
			// Keep bbox corner tolerance slightly loose so near edge results aren't unexpectedly dropped,
			// but trim corners far outside the requested radius.
			continue
		}
		locations = append(locations, loc)
	}

	if center != nil {
		sort.SliceStable(locations, func(i, j int) bool {
			di := mathInf(locations[i].DistanceMeters)
			dj := mathInf(locations[j].DistanceMeters)
			return di < dj
		})
	}

	return SearchResult{
		Locations:  locations,
		Pagination: raw.Pagination,
		BBox:       req.BBox,
		Center:     center,
		RadiusM:    radiusM,
	}, nil
}

// Location returns full detail for a single location UUID.
func (c *Client) Location(ctx context.Context, id string) (Location, error) {
	id = strings.TrimSpace(id)
	if id == "" || strings.ContainsAny(id, "/?# \t\n") {
		return Location{}, &ValidationError{Field: "id", Message: "location id must be a non-empty identifier"}
	}
	var raw RawLocation
	path := "/locations/" + url.PathEscape(id)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return Location{}, err
	}
	return NormalizeLocation(raw, nil), nil
}

// PlanRoute computes an EV route with charging stops, timing, and estimated costs.
func (c *Client) PlanRoute(ctx context.Context, req RouteRequest) (RoutePlan, error) {
	if err := ValidatePoint(req.Origin.Lat, req.Origin.Lon); err != nil {
		return RoutePlan{}, err
	}
	if err := ValidatePoint(req.Destination.Lat, req.Destination.Lon); err != nil {
		return RoutePlan{}, err
	}

	stops := make([]Point, 0, 2+len(req.Waypoints))
	stops = append(stops, req.Origin)
	for _, wp := range req.Waypoints {
		if err := ValidatePoint(wp.Lat, wp.Lon); err != nil {
			return RoutePlan{}, err
		}
		stops = append(stops, wp)
	}
	stops = append(stops, req.Destination)

	battery := defaultIfZero(req.BatteryCapacityKWh, 60)
	maxPower := defaultIfZero(req.MaxPowerKW, 100)
	consumption := defaultIfZero(req.ConsumptionKWh100, 20)
	socOrigin := defaultIfZero(req.SOCOrigin, 100)
	socDest := defaultIfZero(req.SOCDestination, 10)
	socMin := defaultIfZero(req.SOCMin, 15)
	socMax := defaultIfZero(req.SOCMax, 80)
	stopRadius := defaultIfZero(req.StopRadiusMeters, 1000)

	filters := map[string]any{}
	if len(req.ConnectorTypes) > 0 {
		norm := make([]string, 0, len(req.ConnectorTypes))
		for _, ct := range req.ConnectorTypes {
			if n := NormalizeConnectorCode(ct); n != "" {
				norm = append(norm, n)
			}
		}
		if len(norm) > 0 {
			filters["connector_types"] = norm
		}
	}
	if req.PowerMinKW > 0 {
		filters["power_min"] = req.PowerMinKW
	}

	payload := map[string]any{
		"route_stops":                 stops,
		"battery_capacity":            battery,
		"max_power":                   maxPower,
		"consumption":                 consumption,
		"soc_origin":                  socOrigin,
		"soc_destination":             socDest,
		"soc_min":                     socMin,
		"soc_max":                     socMax,
		"charging_stop_radius_meters": stopRadius,
		"filters":                     filters,
	}

	var raw RawRouteResponse
	if err := c.doJSON(ctx, http.MethodPost, "/route_planner", payload, &raw); err != nil {
		return RoutePlan{}, err
	}
	return NormalizeRoutePlan(req.Origin, req.Destination, raw), nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, dest any) error {
	var bodyBytes []byte
	if reqBody != nil {
		var err error
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return &UpstreamError{Detail: "failed to encode request JSON", Err: err}
		}
	}

	err := c.doJSONOnce(ctx, method, path, bodyBytes, dest)
	if err == nil || !isTransientError(ctx, err) {
		return err
	}
	if c.retryDelay > 0 {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(c.retryDelay):
		}
	}
	return c.doJSONOnce(ctx, method, path, bodyBytes, dest)
}

func (c *Client) doJSONOnce(ctx context.Context, method, path string, bodyBytes []byte, dest any) error {
	var bodyReader io.Reader
	if bodyBytes != nil {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return &UpstreamError{Detail: "failed to build request", Err: err}
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/json")
	if bodyBytes != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("x-api-key", c.apiKey)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return &UpstreamError{Detail: "request failed", Err: err}
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return &UpstreamError{StatusCode: resp.StatusCode, Detail: "failed to read response body", Err: err}
	}
	if int64(len(respBody)) > maxResponseBytes {
		return &UpstreamError{StatusCode: resp.StatusCode, Detail: "response exceeded size limit"}
	}

	if resp.StatusCode == http.StatusNotFound {
		var apiErr struct {
			StatusMessage string `json:"status_message"`
			Message       string `json:"message"`
		}
		_ = json.Unmarshal(respBody, &apiErr)
		msg := strings.TrimSpace(apiErr.StatusMessage)
		if msg == "" {
			msg = strings.TrimSpace(apiErr.Message)
		}
		return &NotFoundError{Resource: path, Message: msg}
	}

	if resp.StatusCode != http.StatusOK {
		blocked := resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests
		detail := http.StatusText(resp.StatusCode)
		if len(respBody) > 0 && len(respBody) < 300 {
			detail = strings.TrimSpace(string(respBody))
		}
		return &UpstreamError{
			StatusCode: resp.StatusCode,
			Blocked:    blocked,
			RetryAfter: strings.TrimSpace(resp.Header.Get("Retry-After")),
			Detail:     detail,
		}
	}

	if err := json.Unmarshal(respBody, dest); err != nil {
		return &UpstreamError{StatusCode: resp.StatusCode, Detail: "invalid JSON response", Err: err}
	}
	return nil
}

func isTransientError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Blocked {
		return false
	}
	if ue.StatusCode == 0 {
		return ue.Err != nil && !strings.Contains(ue.Detail, "JSON")
	}
	return ue.StatusCode >= 500 && ue.StatusCode <= 599
}

func defaultIfZero(v, fallback float64) float64 {
	if v <= 0 {
		return fallback
	}
	return v
}

func mathInf(p *float64) float64 {
	if p == nil {
		return 1e18
	}
	return *p
}
