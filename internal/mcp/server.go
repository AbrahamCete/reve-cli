package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

const (
	defaultProtocolVersion = "2025-03-26"
	maxScannerLineBytes    = 10 << 20
)

var supportedProtocolVersions = map[string]bool{
	"2024-11-05": true,
	"2025-03-26": true,
	"2025-06-18": true,
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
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
func ServeStdio(ctx context.Context, client *reve.Client, version string, stdin io.Reader, stdout, _ io.Writer) error {
	if client == nil {
		client = reve.NewClient()
	}
	if version == "" {
		version = "dev"
	}

	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 64*1024), maxScannerLineBytes)
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)

	for scanner.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}

		isNotification := len(req.ID) == 0 || string(req.ID) == "null"
		if isNotification && strings.HasPrefix(req.Method, "notifications/") {
			continue
		}

		resp := handleRequest(ctx, client, version, req)
		if resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}

	return scanner.Err()
}

func handleRequest(ctx context.Context, client *reve.Client, version string, req rpcRequest) *rpcResponse {
	id := req.ID
	if len(id) == 0 {
		id = json.RawMessage("null")
	}

	switch req.Method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		proto := defaultProtocolVersion
		if supportedProtocolVersions[params.ProtocolVersion] {
			proto = params.ProtocolVersion
		}
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Result: map[string]any{
				"protocolVersion": proto,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "reve-cli", "version": version},
			},
		}
	case "ping":
		return &rpcResponse{JSONRPC: "2.0", ID: id, Result: map[string]any{}}
	case "tools/list":
		return &rpcResponse{JSONRPC: "2.0", ID: id, Result: map[string]any{"tools": listTools()}}
	case "tools/call":
		return handleToolCall(ctx, client, id, req.Params)
	default:
		return &rpcResponse{
			JSONRPC: "2.0",
			ID:      id,
			Error:   &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)},
		}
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
			Description: "Search EV charging stations in Spain around (latitude, longitude, radius_meters) or inside an explicit bounding box, with optional connector, power, facility, payment, and live availability filters.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"latitude":        map[string]any{"type": "number", "description": "Center latitude (use with longitude and radius_meters)."},
					"longitude":       map[string]any{"type": "number", "description": "Center longitude."},
					"radius_meters":   map[string]any{"type": "number", "description": "Search radius in meters (default 3000, max 200000)."},
					"latitude_ne":     map[string]any{"type": "number", "description": "Bounding box northeast latitude (alternative to center+radius)."},
					"longitude_ne":    map[string]any{"type": "number", "description": "Bounding box northeast longitude."},
					"latitude_sw":     map[string]any{"type": "number", "description": "Bounding box southwest latitude."},
					"longitude_sw":    map[string]any{"type": "number", "description": "Bounding box southwest longitude."},
					"connector_types": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "OCPI codes or aliases (ccs, type2, chademo, schuko)."},
					"power_min_kw":    map[string]any{"type": "number", "description": "Minimum connector power in kW."},
					"power_max_kw":    map[string]any{"type": "number", "description": "Maximum connector power in kW."},
					"facilities":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"payment_methods": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"available_only":  map[string]any{"type": "boolean", "description": "Filter to stations with at least one AVAILABLE EVSE."},
					"page":            map[string]any{"type": "integer", "minimum": 1},
					"per_page":        map[string]any{"type": "integer", "minimum": 1, "maximum": 100},
				},
			},
			Annotations: ro,
		},
		{
			Name:        "reve_location_detail",
			Description: "Fetch full EVSE, connector, live status, tariff (EUR/kWh + VAT), and opening hours for one REVE location UUID.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"location_id"},
				"properties": map[string]any{
					"location_id": map[string]any{"type": "string", "description": "REVE location UUID."},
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
					"origin_lat":           map[string]any{"type": "number"},
					"origin_lon":           map[string]any{"type": "number"},
					"dest_lat":             map[string]any{"type": "number"},
					"dest_lon":             map[string]any{"type": "number"},
					"battery_capacity_kwh": map[string]any{"type": "number", "description": "Battery capacity in kWh (default 60)."},
					"max_power_kw":         map[string]any{"type": "number", "description": "Vehicle max charge power in kW (default 100)."},
					"consumption_kwh_100":  map[string]any{"type": "number", "description": "Consumption in kWh/100km (default 20)."},
					"soc_origin":           map[string]any{"type": "number", "description": "Starting SoC % (default 100)."},
					"soc_destination":      map[string]any{"type": "number", "description": "Minimum destination SoC % (default 10)."},
					"soc_min":              map[string]any{"type": "number", "description": "Minimum SoC % at stops (default 15)."},
					"soc_max":              map[string]any{"type": "number", "description": "Target SoC % leaving stops (default 80)."},
					"stop_radius_meters":   map[string]any{"type": "number", "description": "Charging stop search radius in meters (default 1000)."},
					"connector_types":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"power_min_kw":         map[string]any{"type": "number"},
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

func handleToolCall(ctx context.Context, client *reve.Client, id json.RawMessage, rawParams json.RawMessage) *rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}}
	}

	switch params.Name {
	case "reve_stats":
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
			Page    int `json:"page"`
			PerPage int `json:"per_page"`
		}
		if len(params.Arguments) > 0 {
			if err := json.Unmarshal(params.Arguments, &args); err != nil {
				return toolErrorResponse(id, "invalid_arguments", err.Error())
			}
		}
		callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
		defer cancel()
		list, err := client.Operators(callCtx, args.Page, args.PerPage)
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, list, false)

	case "reve_catalogs":
		return callCatalogs(ctx, client, id, params.Arguments)

	default:
		return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: -32602, Message: fmt.Sprintf("unknown tool: %s", params.Name)}}
	}
}

func callSearchLocations(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) *rpcResponse {
	var args struct {
		Latitude       *float64 `json:"latitude"`
		Longitude      *float64 `json:"longitude"`
		RadiusMeters   float64  `json:"radius_meters"`
		LatitudeNE     *float64 `json:"latitude_ne"`
		LongitudeNE    *float64 `json:"longitude_ne"`
		LatitudeSW     *float64 `json:"latitude_sw"`
		LongitudeSW    *float64 `json:"longitude_sw"`
		ConnectorTypes []string `json:"connector_types"`
		PowerMinKW     float64  `json:"power_min_kw"`
		PowerMaxKW     float64  `json:"power_max_kw"`
		Facilities     []string `json:"facilities"`
		PaymentMethods []string `json:"payment_methods"`
		AvailableOnly  bool     `json:"available_only"`
		Page           int      `json:"page"`
		PerPage        int      `json:"per_page"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErrorResponse(id, "invalid_arguments", err.Error())
		}
	}

	callCtx, cancel := context.WithTimeout(ctx, reve.DefaultTimeout)
	defer cancel()

	if args.Latitude != nil && args.Longitude != nil {
		radius := args.RadiusMeters
		if radius <= 0 {
			radius = 3000
		}
		res, err := client.SearchNear(callCtx, reve.NearRequest{
			Lat:            *args.Latitude,
			Lon:            *args.Longitude,
			RadiusMeters:   radius,
			ConnectorTypes: args.ConnectorTypes,
			PowerMinKW:     args.PowerMinKW,
			PowerMaxKW:     args.PowerMaxKW,
			Facilities:     args.Facilities,
			PaymentMethods: args.PaymentMethods,
			AvailableOnly:  args.AvailableOnly,
			Page:           args.Page,
			PerPage:        args.PerPage,
		})
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, res, false)
	}

	if args.LatitudeNE != nil && args.LongitudeNE != nil && args.LatitudeSW != nil && args.LongitudeSW != nil {
		res, err := client.SearchBox(callCtx, reve.BoxRequest{
			BBox: reve.BBox{
				LatNE: *args.LatitudeNE, LonNE: *args.LongitudeNE,
				LatSW: *args.LatitudeSW, LonSW: *args.LongitudeSW,
			},
			ConnectorTypes: args.ConnectorTypes,
			PowerMinKW:     args.PowerMinKW,
			PowerMaxKW:     args.PowerMaxKW,
			Facilities:     args.Facilities,
			PaymentMethods: args.PaymentMethods,
			AvailableOnly:  args.AvailableOnly,
			Page:           args.Page,
			PerPage:        args.PerPage,
		})
		if err != nil {
			return mapClientError(id, err)
		}
		return toolJSONResponse(id, res, false)
	}

	return toolErrorResponse(id, "invalid_arguments", "provide either (latitude, longitude) or all four bounding-box coordinates")
}

func callLocationDetail(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) *rpcResponse {
	var args struct {
		LocationID string `json:"location_id"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErrorResponse(id, "invalid_arguments", err.Error())
		}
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

func callPlanRoute(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) *rpcResponse {
	var args struct {
		OriginLat          *float64 `json:"origin_lat"`
		OriginLon          *float64 `json:"origin_lon"`
		DestLat            *float64 `json:"dest_lat"`
		DestLon            *float64 `json:"dest_lon"`
		BatteryCapacityKWh float64  `json:"battery_capacity_kwh"`
		MaxPowerKW         float64  `json:"max_power_kw"`
		ConsumptionKWh100  float64  `json:"consumption_kwh_100"`
		SOCOrigin          float64  `json:"soc_origin"`
		SOCDestination     float64  `json:"soc_destination"`
		SOCMin             float64  `json:"soc_min"`
		SOCMax             float64  `json:"soc_max"`
		StopRadiusMeters   float64  `json:"stop_radius_meters"`
		ConnectorTypes     []string `json:"connector_types"`
		PowerMinKW         float64  `json:"power_min_kw"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErrorResponse(id, "invalid_arguments", err.Error())
		}
	}
	if args.OriginLat == nil || args.OriginLon == nil || args.DestLat == nil || args.DestLon == nil {
		return toolErrorResponse(id, "invalid_arguments", "origin_lat, origin_lon, dest_lat, and dest_lon are required")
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
		PowerMinKW:         args.PowerMinKW,
	})
	if err != nil {
		return mapClientError(id, err)
	}
	return toolJSONResponse(id, plan, false)
}

func callCatalogs(ctx context.Context, client *reve.Client, id json.RawMessage, rawArgs json.RawMessage) *rpcResponse {
	var args struct {
		Catalog string `json:"catalog"`
	}
	if len(rawArgs) > 0 {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return toolErrorResponse(id, "invalid_arguments", err.Error())
		}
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
		return toolErrorResponse(id, "invalid_arguments", "catalog must be one of: connectors, facilities, payments, route-defaults")
	}
}

func mapClientError(id json.RawMessage, err error) *rpcResponse {
	var ve *reve.ValidationError
	if errors.As(err, &ve) {
		return toolErrorResponse(id, "invalid_arguments", ve.Error())
	}
	return toolErrorResponse(id, "upstream_error", err.Error())
}

func toolJSONResponse(id json.RawMessage, payload any, isError bool) *rpcResponse {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return toolErrorResponse(id, "marshal_error", err.Error())
	}
	return &rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: string(encoded)}},
			IsError: isError,
		},
	}
}

func toolErrorResponse(id json.RawMessage, code, msg string) *rpcResponse {
	encoded, _ := json.Marshal(map[string]any{"error": map[string]any{"code": code, "message": msg}})
	return &rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Result: toolCallResult{
			Content: []toolContent{{Type: "text", Text: string(encoded)}},
			IsError: true,
		},
	}
}
