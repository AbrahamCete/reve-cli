package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

const (
	defaultProtocolVersion = "2025-06-18"
	maxScannerLineBytes    = 10 << 20
	maxConcurrentToolCalls = 4
)

// Supported MCP versions that use single-message newline-delimited JSON-RPC over stdio.
var supportedProtocolVersions = map[string]bool{
	"2024-11-05": true,
	"2025-06-18": true,
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

type toolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema map[string]any  `json:"inputSchema"`
	Annotations toolAnnotations `json:"annotations"`
}

type toolContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolContent `json:"content"`
	IsError bool          `json:"isError,omitempty"`
}

// ServeStdio runs a strictly read-only MCP JSON-RPC 2.0 server over stdin/stdout.
// Control messages (ping, notifications/cancelled) are processed promptly while
// tool calls execute on a bounded worker pool.
func ServeStdio(ctx context.Context, client *reve.Client, version string, stdin io.Reader, stdout, _ io.Writer) error {
	if client == nil {
		client = reve.NewClient()
	}
	if version == "" {
		version = "dev"
	}

	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 64*1024), maxScannerLineBytes)

	var writeMu sync.Mutex
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	send := func(resp rpcResponse) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return enc.Encode(resp)
	}

	var inflightMu sync.Mutex
	inflight := map[string]context.CancelFunc{}
	sem := make(chan struct{}, maxConcurrentToolCalls)
	var wg sync.WaitGroup

	defer func() {
		wg.Wait()
	}()

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		// Step 1: JSON syntax validation (-32700 on malformed JSON).
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &raw); err != nil {
			// Distinguishing valid JSON non-objects (e.g. array/number -> -32600) from syntax errors (-32700).
			var anyVal any
			if json.Unmarshal([]byte(line), &anyVal) == nil {
				if err := send(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: "invalid request: expected JSON object"}}); err != nil {
					return err
				}
				continue
			}
			if err := send(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32700, Message: "parse error: " + err.Error()}}); err != nil {
				return err
			}
			continue
		}
		if raw == nil {
			if err := send(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: "invalid request: null"}}); err != nil {
				return err
			}
			continue
		}

		// Step 2: JSON-RPC 2.0 envelope validation (-32600).
		var jrpc string
		if err := json.Unmarshal(raw["jsonrpc"], &jrpc); err != nil || jrpc != "2.0" {
			if err := send(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: "invalid request: jsonrpc must be \"2.0\""}}); err != nil {
				return err
			}
			continue
		}
		var method string
		if err := json.Unmarshal(raw["method"], &method); err != nil || strings.TrimSpace(method) == "" {
			if err := send(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: "invalid request: method must be a non-empty string"}}); err != nil {
				return err
			}
			continue
		}

		idRaw, hasID := raw["id"]
		if !hasID {
			// Valid JSON-RPC notification: NEVER emit a reply.
			if method == "notifications/cancelled" {
				var cparams struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				if json.Unmarshal(raw["params"], &cparams) == nil && len(cparams.RequestID) > 0 {
					key := canonicalID(cparams.RequestID)
					inflightMu.Lock()
					if cancel, ok := inflight[key]; ok {
						cancel()
					}
					inflightMu.Unlock()
				}
			}
			continue
		}

		if !isValidRequestID(idRaw) {
			if err := send(rpcResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{Code: -32600, Message: "invalid request: id must be a string or integer (not null, boolean, float, array, or object)"}}); err != nil {
				return err
			}
			continue
		}

		params := raw["params"]
		switch method {
		case "initialize":
			resp := handleInitialize(idRaw, version, params)
			if err := send(resp); err != nil {
				return err
			}
		case "ping":
			if err := send(rpcResponse{JSONRPC: "2.0", ID: idRaw, Result: map[string]any{}}); err != nil {
				return err
			}
		case "tools/list":
			if err := send(rpcResponse{JSONRPC: "2.0", ID: idRaw, Result: map[string]any{"tools": listTools()}}); err != nil {
				return err
			}
		case "tools/call":
			// Run tool calls asynchronously on bounded workers so ping and cancellation stay responsive.
			idCopy := append(json.RawMessage(nil), idRaw...)
			paramsCopy := append(json.RawMessage(nil), params...)
			key := canonicalID(idCopy)
			reqCtx, cancel := context.WithCancel(ctx)

			inflightMu.Lock()
			inflight[key] = cancel
			inflightMu.Unlock()

			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() {
					cancel()
					inflightMu.Lock()
					delete(inflight, key)
					inflightMu.Unlock()
				}()

				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-reqCtx.Done():
					return
				}

				resp := handleToolCall(reqCtx, client, idCopy, paramsCopy)
				if reqCtx.Err() != nil {
					return
				}
				_ = send(resp)
			}()
		default:
			if err := send(rpcResponse{JSONRPC: "2.0", ID: idRaw, Error: &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", method)}}); err != nil {
				return err
			}
		}
	}

	return scanner.Err()
}

func isValidRequestID(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	if trimmed[0] == '"' {
		var s string
		return json.Unmarshal(trimmed, &s) == nil
	}
	// Accept integer numbers only (reject booleans, objects, arrays, floats).
	if (trimmed[0] >= '0' && trimmed[0] <= '9') || trimmed[0] == '-' {
		if bytes.ContainsAny(trimmed, ".eE") {
			return false
		}
		_, err := strconv.ParseInt(string(trimmed), 10, 64)
		return err == nil
	}
	return false
}

func canonicalID(raw json.RawMessage) string {
	return string(bytes.TrimSpace(raw))
}

func handleInitialize(id json.RawMessage, version string, rawParams json.RawMessage) rpcResponse {
	var params struct {
		ProtocolVersion string          `json:"protocolVersion"`
		Capabilities    json.RawMessage `json:"capabilities"`
		ClientInfo      json.RawMessage `json:"clientInfo"`
	}
	if len(bytes.TrimSpace(rawParams)) > 0 {
		if err := json.Unmarshal(rawParams, &params); err != nil {
			return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid initialize params: " + err.Error()}}
		}
	}
	proto := defaultProtocolVersion
	if supportedProtocolVersions[params.ProtocolVersion] {
		proto = params.ProtocolVersion
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "reve-cli", "version": version},
		},
	}
}

func listTools() []toolDefinition {
	ro := toolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: false,
		IdempotentHint:  true,
		OpenWorldHint:   true,
	}
	return []toolDefinition{
		{
			Name:        "reve_stats",
			Description: "Return national EV charging statistics in Spain from MITECO REVE (operators, locations, chargers, connectors, and OCPI live counts).",
			InputSchema: map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{}},
			Annotations: ro,
		},
		{
			Name:        "reve_search_locations",
			Description: "Search EV charging stations in Spain around (latitude, longitude, radius_meters) OR inside an explicit bounding box (mutually exclusive). Note: REVE paginates upstream before client-side distance sorting and available_only filtering.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"latitude":        map[string]any{"type": "number", "description": "Center latitude (use with longitude and optional radius_meters)."},
					"longitude":       map[string]any{"type": "number", "description": "Center longitude."},
					"radius_meters":   map[string]any{"type": "number", "minimum": 1, "maximum": 200000, "description": "Strict search radius in meters (default 3000, max 200000)."},
					"latitude_ne":     map[string]any{"type": "number", "description": "Bounding box northeast latitude (mutually exclusive with center)."},
					"longitude_ne":    map[string]any{"type": "number", "description": "Bounding box northeast longitude."},
					"latitude_sw":     map[string]any{"type": "number", "description": "Bounding box southwest latitude."},
					"longitude_sw":    map[string]any{"type": "number", "description": "Bounding box southwest longitude."},
					"connector_types": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "OCPI codes or aliases (ccs, type2, chademo, schuko)."},
					"power_min_kw":    map[string]any{"type": "number", "minimum": 0, "description": "Minimum connector power in kW."},
					"power_max_kw":    map[string]any{"type": "number", "minimum": 0, "description": "Maximum connector power in kW."},
					"facilities":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"payment_methods": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"available_only":  map[string]any{"type": "boolean", "description": "Only return stations with an AVAILABLE EVSE matching connector/power filters."},
					"page":            map[string]any{"type": "integer", "minimum": 1},
					"per_page":        map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			Annotations: ro,
		},
		{
			Name:        "reve_location_detail",
			Description: "Fetch EVSE, connector, live status, tariff lower-bound (EUR/kWh + VAT when present), and 24/7 indicator for one REVE location ID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"location_id"},
				"properties": map[string]any{
					"location_id": map[string]any{"type": "string", "minLength": 1, "description": "REVE location identifier."},
				},
			},
			Annotations: ro,
		},
		{
			Name:        "reve_plan_route",
			Description: "Plan an EV trip in Spain via REVE's official route planner, returning total duration, energy consumed, arrival SoC, estimated cost, and charging stops.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"origin_lat", "origin_lon", "dest_lat", "dest_lon"},
				"properties": map[string]any{
					"origin_lat":           map[string]any{"type": "number", "minimum": -90, "maximum": 90},
					"origin_lon":           map[string]any{"type": "number", "minimum": -180, "maximum": 180},
					"dest_lat":             map[string]any{"type": "number", "minimum": -90, "maximum": 90},
					"dest_lon":             map[string]any{"type": "number", "minimum": -180, "maximum": 180},
					"battery_capacity_kwh": map[string]any{"type": "number", "exclusiveMinimum": 0, "description": "Battery capacity in kWh (default 60)."},
					"max_power_kw":         map[string]any{"type": "number", "exclusiveMinimum": 0, "description": "Vehicle max charge power in kW (default 100)."},
					"consumption_kwh_100":  map[string]any{"type": "number", "exclusiveMinimum": 0, "description": "Consumption in kWh/100km (default 20)."},
					"soc_origin":           map[string]any{"type": "number", "minimum": 0, "maximum": 100, "description": "Starting SoC % (default 100)."},
					"soc_destination":      map[string]any{"type": "number", "minimum": 0, "maximum": 100, "description": "Minimum destination SoC % (default 10)."},
					"soc_min":              map[string]any{"type": "number", "minimum": 0, "maximum": 100, "description": "Minimum SoC % at stops (default 15)."},
					"soc_max":              map[string]any{"type": "number", "minimum": 0, "maximum": 100, "description": "Target SoC % leaving stops (default 80)."},
					"stop_radius_meters":   map[string]any{"type": "number", "minimum": 1, "maximum": 200000, "description": "Charging stop search radius in meters (default 1000)."},
					"connector_types":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"power_min_kw":         map[string]any{"type": "number", "minimum": 0},
				},
			},
			Annotations: ro,
		},
		{
			Name:        "reve_list_operators",
			Description: "List Spanish EV charge point operators (CPOs) registered in REVE (paginated).",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"page":     map[string]any{"type": "integer", "minimum": 1},
					"per_page": map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			Annotations: ro,
		},
		{
			Name:        "reve_catalogs",
			Description: "Fetch official REVE reference catalogs: connectors, facilities, payments, or route-defaults.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"catalog"},
				"properties": map[string]any{
					"catalog": map[string]any{
						"type": "string",
						"enum": []string{"connectors", "facilities", "payments", "route-defaults"},
					},
				},
			},
			Annotations: ro,
		},
	}
}

func decodeStrictArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		trimmed = []byte("{}")
	}
	if trimmed[0] != '{' {
		return errors.New("arguments must be a JSON object")
	}
	// Reject explicit JSON null values on any provided property so null never silently becomes zero/false.
	var keyCheck map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &keyCheck); err != nil {
		return err
	}
	for k, v := range keyCheck {
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return fmt.Errorf("argument %q must not be null", k)
		}
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func invalidParamsError(id json.RawMessage, msg string) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid arguments: " + msg}}
}

func handleToolCall(ctx context.Context, client *reve.Client, id json.RawMessage, rawParams json.RawMessage) rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil || strings.TrimSpace(params.Name) == "" {
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid tools/call params"}}
	}

	switch params.Name {
	case "reve_stats":
		var empty struct{}
		if err := decodeStrictArgs(params.Arguments, &empty); err != nil {
			return invalidParamsError(id, err.Error())
		}
		callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
		defer cancel()
		stats, err := client.Stats(callCtx)
		if err != nil {
			return toolErrorResponse(id, "upstream_error", err.Error())
		}
		return toolJSONResponse(id, stats, false)

	case "reve_search_locations":
		return callSearchLocations(ctx, client, id, params.Arguments)

	case "reve_location_detail":
		return callLocationDetail(ctx, client, id, params.Arguments)

	case "reve_plan_route":
		return callPlanRoute(ctx, client, id, params.Arguments)

	case "reve_list_operators":
		var args struct {
			Page    *int `json:"page"`
			PerPage *int `json:"per_page"`
		}
		if err := decodeStrictArgs(params.Arguments, &args); err != nil {
			return invalidParamsError(id, err.Error())
		}
		page, perPage := 1, 20
		if args.Page != nil {
			page = *args.Page
		}
		if args.PerPage != nil {
			perPage = *args.PerPage
		}
		callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
		defer cancel()
		list, err := client.Operators(callCtx, page, perPage)
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, list, false)

	case "reve_catalogs":
		return callCatalogs(ctx, client, id, params.Arguments)

	default:
		return rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}}
	}
}

func callSearchLocations(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) rpcResponse {
	var args struct {
		Latitude       *float64 `json:"latitude"`
		Longitude      *float64 `json:"longitude"`
		RadiusMeters   *float64 `json:"radius_meters"`
		LatitudeNE     *float64 `json:"latitude_ne"`
		LongitudeNE    *float64 `json:"longitude_ne"`
		LatitudeSW     *float64 `json:"latitude_sw"`
		LongitudeSW    *float64 `json:"longitude_sw"`
		ConnectorTypes []string `json:"connector_types"`
		PowerMinKW     *float64 `json:"power_min_kw"`
		PowerMaxKW     *float64 `json:"power_max_kw"`
		Facilities     []string `json:"facilities"`
		PaymentMethods []string `json:"payment_methods"`
		AvailableOnly  bool     `json:"available_only"`
		Page           *int     `json:"page"`
		PerPage        *int     `json:"per_page"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return invalidParamsError(id, err.Error())
	}

	hasCenter := args.Latitude != nil || args.Longitude != nil || args.RadiusMeters != nil
	hasBox := args.LatitudeNE != nil || args.LongitudeNE != nil || args.LatitudeSW != nil || args.LongitudeSW != nil
	if hasCenter && hasBox {
		return invalidParamsError(id, "provide either center (latitude/longitude/radius_meters) OR bounding box (latitude_ne/longitude_ne/latitude_sw/longitude_sw), not both")
	}
	if !hasCenter && !hasBox {
		return invalidParamsError(id, "provide either (latitude, longitude) or all four bounding-box coordinates")
	}

	page, perPage := 1, 20
	if args.Page != nil {
		page = *args.Page
	}
	if args.PerPage != nil {
		perPage = *args.PerPage
	}
	var powerMin, powerMax float64
	if args.PowerMinKW != nil {
		powerMin = *args.PowerMinKW
	}
	if args.PowerMaxKW != nil {
		powerMax = *args.PowerMaxKW
	}

	callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
	defer cancel()

	if hasCenter {
		if args.Latitude == nil || args.Longitude == nil {
			return invalidParamsError(id, "both latitude and longitude are required for center search")
		}
		radius := 3000.0
		if args.RadiusMeters != nil {
			radius = *args.RadiusMeters
			if math.IsNaN(radius) || math.IsInf(radius, 0) || radius < 1 {
				return invalidParamsError(id, "radius_meters must be >= 1")
			}
		}
		res, err := client.SearchNear(callCtx, reve.NearRequest{
			Lat:            *args.Latitude,
			Lon:            *args.Longitude,
			RadiusMeters:   radius,
			ConnectorTypes: args.ConnectorTypes,
			PowerMinKW:     powerMin,
			PowerMaxKW:     powerMax,
			Facilities:     args.Facilities,
			PaymentMethods: args.PaymentMethods,
			AvailableOnly:  args.AvailableOnly,
			Page:           page,
			PerPage:        perPage,
		})
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, res, false)
	}

	if args.LatitudeNE == nil || args.LongitudeNE == nil || args.LatitudeSW == nil || args.LongitudeSW == nil {
		return invalidParamsError(id, "all four bounding-box coordinates (latitude_ne, longitude_ne, latitude_sw, longitude_sw) are required")
	}
	res, err := client.SearchBox(callCtx, reve.BoxRequest{
		BBox: reve.BBox{
			LatNE: *args.LatitudeNE, LonNE: *args.LongitudeNE,
			LatSW: *args.LatitudeSW, LonSW: *args.LongitudeSW,
		},
		ConnectorTypes: args.ConnectorTypes,
		PowerMinKW:     powerMin,
		PowerMaxKW:     powerMax,
		Facilities:     args.Facilities,
		PaymentMethods: args.PaymentMethods,
		AvailableOnly:  args.AvailableOnly,
		Page:           page,
		PerPage:        perPage,
	})
	if err != nil {
		return mapClientError(id, err)
	}
	return toolJSONResponse(id, res, false)
}

func callLocationDetail(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) rpcResponse {
	var args struct {
		LocationID string `json:"location_id"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return invalidParamsError(id, err.Error())
	}
	if strings.TrimSpace(args.LocationID) == "" {
		return invalidParamsError(id, "location_id is required")
	}
	callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
	defer cancel()

	loc, err := client.Location(callCtx, args.LocationID)
	if err == nil {
		return toolJSONResponse(id, map[string]any{"found": true, "location": loc}, false)
	}
	var nf *reve.NotFoundError
	if errors.As(err, &nf) {
		return toolJSONResponse(id, map[string]any{
			"found":       false,
			"location_id": args.LocationID,
			"message":     nf.Error(),
		}, false)
	}
	return mapClientError(id, err)
}

func callPlanRoute(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) rpcResponse {
	var args struct {
		OriginLat          *float64 `json:"origin_lat"`
		OriginLon          *float64 `json:"origin_lon"`
		DestLat            *float64 `json:"dest_lat"`
		DestLon            *float64 `json:"dest_lon"`
		BatteryCapacityKWh *float64 `json:"battery_capacity_kwh"`
		MaxPowerKW         *float64 `json:"max_power_kw"`
		ConsumptionKWh100  *float64 `json:"consumption_kwh_100"`
		SOCOrigin          *float64 `json:"soc_origin"`
		SOCDestination     *float64 `json:"soc_destination"`
		SOCMin             *float64 `json:"soc_min"`
		SOCMax             *float64 `json:"soc_max"`
		StopRadiusMeters   *float64 `json:"stop_radius_meters"`
		ConnectorTypes     []string `json:"connector_types"`
		PowerMinKW         *float64 `json:"power_min_kw"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return invalidParamsError(id, err.Error())
	}
	if args.OriginLat == nil || args.OriginLon == nil || args.DestLat == nil || args.DestLon == nil {
		return invalidParamsError(id, "origin_lat, origin_lon, dest_lat, and dest_lon are required")
	}
	var powerMin float64
	if args.PowerMinKW != nil {
		powerMin = *args.PowerMinKW
	}

	callCtx, cancel := context.WithTimeout(ctx, reve.DefaultRouteTimeout)
	defer cancel()

	plan, err := client.PlanRoute(callCtx, reve.RouteRequest{
		Origin:             reve.Point{Lat: *args.OriginLat, Lon: *args.OriginLon},
		Destination:        reve.Point{Lat: *args.DestLat, Lon: *args.DestLon},
		BatteryCapacityKWh: args.BatteryCapacityKWh,
		MaxPowerKW:         args.MaxPowerKW,
		ConsumptionKWh100:  args.ConsumptionKWh100,
		SOCOrigin:          args.SOCOrigin,
		SOCDestination:     args.SOCDestination,
		SOCMin:             args.SOCMin,
		SOCMax:             args.SOCMax,
		StopRadiusMeters:   args.StopRadiusMeters,
		ConnectorTypes:     args.ConnectorTypes,
		PowerMinKW:         powerMin,
	})
	if err != nil {
		return mapClientError(id, err)
	}
	return toolJSONResponse(id, plan, false)
}

func callCatalogs(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) rpcResponse {
	var args struct {
		Catalog string `json:"catalog"`
	}
	if err := decodeStrictArgs(rawArgs, &args); err != nil {
		return invalidParamsError(id, err.Error())
	}
	callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
	defer cancel()

	switch strings.ToLower(strings.TrimSpace(args.Catalog)) {
	case "connectors":
		out, err := client.ConnectorTypes(callCtx)
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, out, false)
	case "facilities":
		out, err := client.Facilities(callCtx)
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, out, false)
	case "payments":
		out, err := client.PaymentMethods(callCtx)
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, out, false)
	case "route-defaults":
		out, err := client.RouteDefaults(callCtx)
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, out, false)
	default:
		return invalidParamsError(id, "catalog must be one of: connectors, facilities, payments, route-defaults")
	}
}

func mapClientError(id json.RawMessage, err error) rpcResponse {
	var ve *reve.ValidationError
	if errors.As(err, &ve) {
		return invalidParamsError(id, ve.Error())
	}
	var nre *reve.NoRouteError
	if errors.As(err, &nre) {
		return toolErrorResponse(id, "no_route", nre.Error())
	}
	return toolErrorResponse(id, "upstream_error", err.Error())
}

func toolJSONResponse(id json.RawMessage, payload any, isError bool) rpcResponse {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return toolErrorResponse(id, "marshal_error", err.Error())
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: string(encoded)}},
			IsError: isError,
		},
	}
}

func toolErrorResponse(id json.RawMessage, code, msg string) rpcResponse {
	encoded, _ := json.Marshal(map[string]any{"error": map[string]any{"code": code, "message": msg}})
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: string(encoded)}},
			IsError: true,
		},
	}
}
