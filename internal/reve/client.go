package reve

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is REVE's public keyless API host.
	DefaultBaseURL = "https://www.mapareve.es/api/public/v1"

	// DefaultTimeout bounds ordinary HTTP lookups when ctx has no deadline.
	DefaultTimeout = 20 * time.Second

	// DefaultRouteTimeout bounds POST /route_planner calls when ctx has no deadline.
	DefaultRouteTimeout = 45 * time.Second

	// DefaultRetryDelay is the pause before a single retry on transient 5xx/network errors.
	DefaultRetryDelay = 500 * time.Millisecond

	// DefaultUserAgent identifies this CLI honestly without spoofing browsers.
	DefaultUserAgent = "reve-cli/0.1.0 (+https://github.com/AbrahamCete/reve-cli)"

	maxResponseBytes = 8 << 20 // 8 MiB safety cap
)

// Client queries Spain's official REVE EV charging network (keyless public API).
type Client struct {
	baseURL    string
	httpClient *http.Client
	userAgent  string
	retryDelay time.Duration
}

// ClientOption customizes a Client.
type ClientOption func(*Client)

// WithBaseURL overrides the upstream base URL.
func WithBaseURL(baseURL string) ClientOption {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
}

// WithHTTPClient supplies a custom HTTP client (a same-origin CheckRedirect guard is enforced).
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			cloned := *hc
			cloned.Timeout = 0 // operation deadlines come from ctx so long routes aren't chopped
			cloned.CheckRedirect = sameOriginCheckRedirect
			c.httpClient = &cloned
		}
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

// NewClient constructs a Client with safe defaults and same-origin redirect enforcement.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		httpClient: &http.Client{
			CheckRedirect: sameOriginCheckRedirect,
		},
		userAgent:  DefaultUserAgent,
		retryDelay: DefaultRetryDelay,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// sameOriginCheckRedirect blocks cross-origin and HTTPS->HTTP downgrade redirects.
func sameOriginCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	if len(via) == 0 {
		return nil
	}
	orig := via[0].URL
	next := req.URL
	if !strings.EqualFold(orig.Scheme, next.Scheme) || !strings.EqualFold(orig.Host, next.Host) {
		return fmt.Errorf("blocked cross-origin redirect from %s://%s to %s://%s", orig.Scheme, orig.Host, next.Scheme, next.Host)
	}
	return nil
}

// Stats returns national counts of operators, locations, chargers, and connectors.
func (c *Client) Stats(ctx context.Context) (Stats, error) {
	var raw []RawStatItem
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, "/stats", nil, &raw, false); err != nil {
		return Stats{}, err
	}
	return NormalizeStats(raw)
}

// Operators returns a paginated list of charge point operators (CPOs).
func (c *Client) Operators(ctx context.Context, page, perPage int) (CPOList, error) {
	if page < 1 {
		return CPOList{}, &ValidationError{Field: "page", Message: "must be >= 1"}
	}
	if perPage < 1 || perPage > 100 {
		return CPOList{}, &ValidationError{Field: "per_page", Message: "must be between 1 and 100"}
	}
	var raw struct {
		Data       []CPO       `json:"data"`
		Pagination *Pagination `json:"pagination"`
	}
	path := fmt.Sprintf("/cpos?page=%d&per_page=%d", page, perPage)
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, path, nil, &raw, false); err != nil {
		return CPOList{}, err
	}
	if raw.Data == nil || raw.Pagination == nil {
		return CPOList{}, &UpstreamError{Detail: "operators response missing data or pagination"}
	}
	return CPOList{Data: raw.Data, Pagination: *raw.Pagination}, nil
}

// ConnectorTypes returns the official list of supported connector standard codes.
func (c *Client) ConnectorTypes(ctx context.Context) ([]CatalogItem, error) {
	var out []CatalogItem
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, "/connector_types", nil, &out, false); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, &UpstreamError{Detail: "connector_types response was null"}
	}
	return out, nil
}

// Facilities returns the catalog of nearby amenities (CAFE, HOTEL, PARKING_LOT, etc.).
func (c *Client) Facilities(ctx context.Context) ([]CatalogItem, error) {
	var out []CatalogItem
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, "/facilities", nil, &out, false); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, &UpstreamError{Detail: "facilities response was null"}
	}
	return out, nil
}

// PaymentMethods returns the catalog of supported payment methods.
func (c *Client) PaymentMethods(ctx context.Context) ([]CatalogItem, error) {
	var out []CatalogItem
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, "/payment_methods", nil, &out, false); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, &UpstreamError{Detail: "payment_methods response was null"}
	}
	return out, nil
}

// RouteDefaults returns REVE's default route planner vehicle parameters.
func (c *Client) RouteDefaults(ctx context.Context) (RouteDefaults, error) {
	var out RouteDefaults
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, "/route_planner/parameters", nil, &out, false); err != nil {
		return RouteDefaults{}, err
	}
	if out.BatteryCapacity <= 0 || out.Consumption <= 0 {
		return RouteDefaults{}, &UpstreamError{Detail: "route_planner/parameters response missing required fields"}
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

func validateFiniteNonNeg(field string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return &ValidationError{Field: field, Message: "must be a finite number >= 0"}
	}
	return nil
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
	if err := validateFiniteNonNeg("min_power", req.PowerMinKW); err != nil {
		return SearchResult{}, err
	}
	if err := validateFiniteNonNeg("max_power", req.PowerMaxKW); err != nil {
		return SearchResult{}, err
	}
	if req.PowerMinKW > 0 && req.PowerMaxKW > 0 && req.PowerMinKW > req.PowerMaxKW {
		return SearchResult{}, &ValidationError{Field: "power", Message: "min_power must be <= max_power"}
	}
	if req.Page < 1 {
		return SearchResult{}, &ValidationError{Field: "page", Message: "must be >= 1"}
	}
	if req.PerPage < 1 || req.PerPage > 100 {
		return SearchResult{}, &ValidationError{Field: "per_page", Message: "must be between 1 and 100"}
	}

	payload := map[string]any{
		"latitude_ne":  req.BBox.LatNE,
		"longitude_ne": req.BBox.LonNE,
		"latitude_sw":  req.BBox.LatSW,
		"longitude_sw": req.BBox.LonSW,
	}
	var normConnectors []string
	if len(req.ConnectorTypes) > 0 {
		for _, ct := range req.ConnectorTypes {
			if n := NormalizeConnectorCode(ct); n != "" {
				normConnectors = append(normConnectors, n)
			}
		}
		if len(normConnectors) > 0 {
			payload["connector_types"] = normConnectors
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
		Pagination *Pagination   `json:"pagination"`
	}
	path := fmt.Sprintf("/locations?page=%d&per_page=%d", req.Page, req.PerPage)
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodPost, path, payload, &raw, false); err != nil {
		return SearchResult{}, err
	}
	if raw.Data == nil || raw.Pagination == nil {
		return SearchResult{}, &UpstreamError{Detail: "locations response missing data or pagination"}
	}

	criteria := &MatchCriteria{
		ConnectorTypes: normConnectors,
		PowerMinKW:     req.PowerMinKW,
		PowerMaxKW:     req.PowerMaxKW,
	}
	hasCriteria := len(normConnectors) > 0 || req.PowerMinKW > 0 || req.PowerMaxKW > 0

	locations := make([]Location, 0, len(raw.Data))
	for _, rloc := range raw.Data {
		loc := normalizeLocationWithCriteria(rloc, center, criteria)
		if center != nil && radiusM > 0 {
			// Strict radius check on unrounded distance; exclude unknown coordinates.
			if loc.DistanceMeters == nil || *loc.DistanceMeters > radiusM {
				continue
			}
			rounded := math.Round(*loc.DistanceMeters)
			loc.DistanceMeters = &rounded
		}
		if req.AvailableOnly {
			if hasCriteria {
				if loc.MatchingAvailableEVSEs == nil || *loc.MatchingAvailableEVSEs == 0 {
					continue
				}
			} else if loc.AvailableEVSEs == 0 {
				continue
			}
		}
		locations = append(locations, loc)
	}

	if center != nil {
		sort.SliceStable(locations, func(i, j int) bool {
			return mathInf(locations[i].DistanceMeters) < mathInf(locations[j].DistanceMeters)
		})
	}

	hasMore := raw.Pagination.Next != nil || (raw.Pagination.TotalPages > 0 && raw.Pagination.Page < raw.Pagination.TotalPages)
	return SearchResult{
		Locations:       locations,
		ReturnedCount:   len(locations),
		PageLocalFilter: center != nil || req.AvailableOnly,
		HasMorePages:    hasMore,
		Pagination:      *raw.Pagination,
		BBox:            req.BBox,
		Center:          center,
		RadiusM:         radiusM,
	}, nil
}

// Location returns full detail for a single location identifier.
func (c *Client) Location(ctx context.Context, id string) (Location, error) {
	id = strings.TrimSpace(id)
	if id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\?# \t\n\r") {
		return Location{}, &ValidationError{Field: "id", Message: "location id must be a non-empty identifier without path separators"}
	}
	var raw RawLocation
	path := "/locations/" + url.PathEscape(id)
	if err := c.doJSON(ctx, DefaultTimeout, http.MethodGet, path, nil, &raw, true); err != nil {
		return Location{}, err
	}
	if strings.TrimSpace(raw.ID) == "" || !strings.EqualFold(strings.TrimSpace(raw.ID), id) {
		return Location{}, &UpstreamError{Detail: fmt.Sprintf("location detail returned unexpected id %q for requested %q", raw.ID, id)}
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

	battery, err := resolvePositive("battery_capacity", req.BatteryCapacityKWh, 60)
	if err != nil {
		return RoutePlan{}, err
	}
	maxPower, err := resolvePositive("max_power", req.MaxPowerKW, 100)
	if err != nil {
		return RoutePlan{}, err
	}
	consumption, err := resolvePositive("consumption", req.ConsumptionKWh100, 20)
	if err != nil {
		return RoutePlan{}, err
	}
	socOrigin, err := resolvePercent("soc_origin", req.SOCOrigin, 100)
	if err != nil {
		return RoutePlan{}, err
	}
	socDest, err := resolvePercent("soc_destination", req.SOCDestination, 10)
	if err != nil {
		return RoutePlan{}, err
	}
	socMin, err := resolvePercent("soc_min", req.SOCMin, 15)
	if err != nil {
		return RoutePlan{}, err
	}
	socMax, err := resolvePercent("soc_max", req.SOCMax, 80)
	if err != nil {
		return RoutePlan{}, err
	}
	if socMin > socMax {
		return RoutePlan{}, &ValidationError{Field: "soc_min", Message: "soc_min must be <= soc_max"}
	}
	stopRadius, err := resolvePositive("stop_radius", req.StopRadiusMeters, 1000)
	if err != nil {
		return RoutePlan{}, err
	}
	if stopRadius > maxSearchRadiusM {
		return RoutePlan{}, &ValidationError{Field: "stop_radius", Message: fmt.Sprintf("must be <= %.0f meters", maxSearchRadiusM)}
	}
	if err := validateFiniteNonNeg("min_power", req.PowerMinKW); err != nil {
		return RoutePlan{}, err
	}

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
	if err := c.doJSON(ctx, DefaultRouteTimeout, http.MethodPost, "/route_planner", payload, &raw, false); err != nil {
		return RoutePlan{}, err
	}
	return NormalizeRoutePlan(req.Origin, req.Destination, socDest, raw)
}

func resolvePositive(field string, ptr *float64, fallback float64) (float64, error) {
	if ptr == nil {
		return fallback, nil
	}
	v := *ptr
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, &ValidationError{Field: field, Message: "must be a finite number > 0"}
	}
	return v, nil
}

func resolvePercent(field string, ptr *float64, fallback float64) (float64, error) {
	if ptr == nil {
		return fallback, nil
	}
	v := *ptr
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
		return 0, &ValidationError{Field: field, Message: "must be between 0 and 100"}
	}
	return v, nil
}

func (c *Client) doJSON(ctx context.Context, defaultTimeout time.Duration, method, path string, reqBody any, dest any, allowNotFound bool) error {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultTimeout)
		defer cancel()
	}

	var bodyBytes []byte
	if reqBody != nil {
		var err error
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return &UpstreamError{Detail: "failed to encode request JSON", Err: err}
		}
	}

	err := c.doJSONOnce(ctx, method, path, bodyBytes, dest, allowNotFound)
	if err == nil || !isTransientError(ctx, err) {
		return err
	}
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= c.retryDelay+time.Second {
		return err
	}
	if c.retryDelay > 0 {
		select {
		case <-ctx.Done():
			return err
		case <-time.After(c.retryDelay):
		}
	}
	return c.doJSONOnce(ctx, method, path, bodyBytes, dest, allowNotFound)
}

func (c *Client) doJSONOnce(ctx context.Context, method, path string, bodyBytes []byte, dest any, allowNotFound bool) error {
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

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return &UpstreamError{Detail: "request failed", Err: err}
	}
	defer resp.Body.Close()

	// Classify 403/429 blocks at headers BEFORE reading the body so slow block responses
	// never disguise a block as a body-read timeout.
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		return &UpstreamError{
			StatusCode: resp.StatusCode,
			Blocked:    true,
			RetryAfter: strings.TrimSpace(resp.Header.Get("Retry-After")),
			Detail:     http.StatusText(resp.StatusCode),
		}
	}

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return &UpstreamError{StatusCode: resp.StatusCode, Detail: "failed to read response body", Err: err}
	}
	if int64(len(respBody)) > maxResponseBytes {
		return &UpstreamError{StatusCode: resp.StatusCode, Detail: "response exceeded size limit"}
	}

	if resp.StatusCode == http.StatusNotFound && allowNotFound {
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
		detail := http.StatusText(resp.StatusCode)
		if len(respBody) > 0 && len(respBody) < 300 {
			detail = strings.TrimSpace(string(respBody))
		}
		return &UpstreamError{
			StatusCode: resp.StatusCode,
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
	if ue.Detail == "invalid JSON response" || ue.Detail == "response exceeded size limit" {
		return false
	}
	if ue.StatusCode == 0 {
		return ue.Err != nil
	}
	if ue.StatusCode == http.StatusOK && ue.Err != nil {
		// Interrupted body read on a 200 response can be retried once.
		return true
	}
	return ue.StatusCode >= 500 && ue.StatusCode <= 599
}

func mathInf(p *float64) float64 {
	if p == nil {
		return 1e18
	}
	return *p
}
