package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

// BuildInfo carries release metadata injected at build time.
type BuildInfo struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
}

// MCPRunner executes the stdio MCP server when `reve mcp` is invoked.
type MCPRunner func(ctx context.Context, client *reve.Client, version string, stdin io.Reader, stdout, stderr io.Writer) error

// AppConfig configures CLI dependencies.
type AppConfig struct {
	Client    *reve.Client
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	Version   BuildInfo
	MCPRunner MCPRunner
}

// App is the command-line dispatcher for reve-cli.
type App struct {
	client    *reve.Client
	configErr error
	stdin     io.Reader
	stdout    io.Writer
	stderr    io.Writer
	version   BuildInfo
	mcpRunner MCPRunner
}

// NewApp constructs an App with safe defaults (strictly keyless public REVE API).
func NewApp(cfg AppConfig) *App {
	client := cfg.Client
	var configErr error
	if client == nil {
		var opts []reve.ClientOption
		if base := strings.TrimSpace(os.Getenv("REVE_BASE_URL")); base != "" {
			if err := validateLoopbackBaseURL(base); err != nil {
				configErr = err
			} else {
				opts = append(opts, reve.WithBaseURL(base))
			}
		}
		client = reve.NewClient(opts...)
	}
	stdin := cfg.Stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	stdout := cfg.Stdout
	if stdout == nil {
		stdout = os.Stdout
	}
	stderr := cfg.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	version := cfg.Version
	if version.Version == "" {
		version.Version = "dev"
	}
	return &App{
		client:    client,
		configErr: configErr,
		stdin:     stdin,
		stdout:    stdout,
		stderr:    stderr,
		version:   version,
		mcpRunner: cfg.MCPRunner,
	}
}

// validateLoopbackBaseURL restricts REVE_BASE_URL to localhost/loopback hosts
// for local mock testing so coordinates cannot be silently sent to arbitrary hosts.
func validateLoopbackBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("REVE_BASE_URL must be a valid http(s) loopback URL (localhost, 127.0.0.1, or ::1)")
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return fmt.Errorf("REVE_BASE_URL only allows loopback hosts (localhost, 127.0.0.1, ::1), got %q", u.Hostname())
	}
	return nil
}

// Run dispatches subcommands and returns one of the stable Exit* codes.
func (a *App) Run(args []string) int {
	if len(args) == 0 {
		a.printRootHelp()
		return ExitOK
	}

	switch args[0] {
	case "help", "-h", "--help":
		a.printRootHelp()
		return ExitOK
	case "version", "-v", "--version":
		return a.runVersion(args[1:])
	case "stats", "near", "box", "show", "route", "cpos", "catalog", "mcp":
		if a.configErr != nil {
			a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: a.configErr.Error()})
			return ExitUsage
		}
		switch args[0] {
		case "stats":
			return a.runStats(args[1:])
		case "near":
			return a.runNear(args[1:])
		case "box":
			return a.runBox(args[1:])
		case "show":
			return a.runShow(args[1:])
		case "route":
			return a.runRoute(args[1:])
		case "cpos":
			return a.runCPOs(args[1:])
		case "catalog":
			return a.runCatalog(args[1:])
		case "mcp":
			return a.runMCP(args[1:])
		}
		return ExitError
	default:
		a.writeError(false, ErrorDetail{
			Code:    "invalid_usage",
			Message: fmt.Sprintf("unknown command %q (run `reve --help` for usage)", args[0]),
		})
		return ExitUsage
	}
}

func (a *App) validateTimeout(d time.Duration, human bool) bool {
	if d <= 0 {
		a.writeError(human, ErrorDetail{Code: "invalid_usage", Message: "--timeout must be greater than 0"})
		return false
	}
	return true
}

func (a *App) runVersion(args []string) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	human := fs.Bool("human", false, "human-readable output")
	ordered, err := reorderFlags(args, map[string]bool{"human": true, "h": true, "help": true})
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve version [--human]")
			return ExitOK
		}
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("unexpected arguments: %v", fs.Args())})
		return ExitUsage
	}
	if *human {
		fmt.Fprintf(a.stdout, "reve %s (%s %s)\n", a.version.Version, a.version.Commit, a.version.Date)
		return ExitOK
	}
	return a.emitJSON(a.version)
}

func (a *App) runStats(args []string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultTimeout, "HTTP timeout")
	ordered, err := reorderFlags(args, map[string]bool{"human": true, "h": true, "help": true})
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve stats [--human] [--timeout 20s]")
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("stats takes no positional arguments (got %v; use --human=false for boolean values)", fs.Args())})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	stats, err := a.client.Stats(ctx)
	if err != nil {
		return a.handleError(*human, err)
	}
	if *human {
		writeHumanStats(a.stdout, stats)
		return ExitOK
	}
	return a.emitJSON(stats)
}

func (a *App) runNear(args []string) int {
	fs := flag.NewFlagSet("near", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	lat := fs.Float64("lat", math.NaN(), "center latitude")
	lon := fs.Float64("lon", math.NaN(), "center longitude")
	at := fs.String("at", "", "center coordinates as 'lat,lon'")
	city := fs.String("city", "", "Spanish city center shortcut")
	radius := fs.Float64("radius", 3000, "search radius in meters")
	connector := fs.String("connector", "", "comma-separated connector codes or aliases")
	minPower := fs.Float64("min-power", 0, "minimum power in kW")
	maxPower := fs.Float64("max-power", 0, "maximum power in kW")
	facility := fs.String("facility", "", "comma-separated facility codes")
	payment := fs.String("payment", "", "comma-separated payment method codes")
	available := fs.Bool("available", false, "keep only locations with a matching AVAILABLE EVSE")
	page := fs.Int("page", 1, "page number")
	limit := fs.Int("limit", 20, "results per page (max 100)")
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultTimeout, "HTTP timeout")

	boolFlags := map[string]bool{"available": true, "human": true, "h": true, "help": true}
	ordered, err := reorderFlags(args, boolFlags)
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printNearHelp()
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("near takes no positional arguments (got %v; use --available=false for boolean values)", fs.Args())})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}

	hasLatLon := !math.IsNaN(*lat) || !math.IsNaN(*lon)
	selectors := 0
	if *at != "" {
		selectors++
	}
	if *city != "" {
		selectors++
	}
	if hasLatLon {
		selectors++
	}
	if selectors == 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "provide exactly one of --lat/--lon, --at 'lat,lon', or --city <name>"})
		return ExitUsage
	}
	if selectors > 1 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "choose only one center selector: --lat/--lon, --at, or --city"})
		return ExitUsage
	}

	var center reve.Point
	switch {
	case *at != "":
		center, err = reve.ParseCoord(*at)
	case *city != "":
		center, err = ResolvePoint(*city)
	default:
		if math.IsNaN(*lat) || math.IsNaN(*lon) {
			err = &reve.ValidationError{Field: "coordinates", Message: "both --lat and --lon must be provided together"}
		} else {
			center = reve.Point{Lat: *lat, Lon: *lon}
			err = reve.ValidatePoint(center.Lat, center.Lon)
		}
	}
	if err != nil {
		return a.handleError(*human, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	res, err := a.client.SearchNear(ctx, reve.NearRequest{
		Lat:            center.Lat,
		Lon:            center.Lon,
		RadiusMeters:   *radius,
		ConnectorTypes: splitCSV(*connector),
		PowerMinKW:     *minPower,
		PowerMaxKW:     *maxPower,
		Facilities:     splitCSV(*facility),
		PaymentMethods: splitCSV(*payment),
		AvailableOnly:  *available,
		Page:           *page,
		PerPage:        *limit,
	})
	if err != nil {
		return a.handleError(*human, err)
	}
	if *human {
		writeHumanSearch(a.stdout, res)
		return ExitOK
	}
	return a.emitJSON(res)
}

func (a *App) runBox(args []string) int {
	fs := flag.NewFlagSet("box", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	ne := fs.String("ne", "", "northeast corner 'lat,lon' (required)")
	sw := fs.String("sw", "", "southwest corner 'lat,lon' (required)")
	connector := fs.String("connector", "", "comma-separated connector codes or aliases")
	minPower := fs.Float64("min-power", 0, "minimum power in kW")
	maxPower := fs.Float64("max-power", 0, "maximum power in kW")
	facility := fs.String("facility", "", "comma-separated facility codes")
	payment := fs.String("payment", "", "comma-separated payment method codes")
	available := fs.Bool("available", false, "keep only locations with a matching AVAILABLE EVSE")
	page := fs.Int("page", 1, "page number")
	limit := fs.Int("limit", 20, "results per page (max 100)")
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultTimeout, "HTTP timeout")

	boolFlags := map[string]bool{"available": true, "human": true, "h": true, "help": true}
	ordered, err := reorderFlags(args, boolFlags)
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve box --ne <lat,lon> --sw <lat,lon> [--connector ccs] [--min-power 50] [--max-power 0] [--available] [--page 1] [--limit 20] [--timeout 20s] [--human]")
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("box takes no positional arguments (got %v)", fs.Args())})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}

	if *ne == "" || *sw == "" {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "both --ne and --sw ('lat,lon') are required"})
		return ExitUsage
	}
	pNE, err := reve.ParseCoord(*ne)
	if err != nil {
		return a.handleError(*human, err)
	}
	pSW, err := reve.ParseCoord(*sw)
	if err != nil {
		return a.handleError(*human, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	res, err := a.client.SearchBox(ctx, reve.BoxRequest{
		BBox: reve.BBox{
			LatNE: pNE.Lat, LonNE: pNE.Lon,
			LatSW: pSW.Lat, LonSW: pSW.Lon,
		},
		ConnectorTypes: splitCSV(*connector),
		PowerMinKW:     *minPower,
		PowerMaxKW:     *maxPower,
		Facilities:     splitCSV(*facility),
		PaymentMethods: splitCSV(*payment),
		AvailableOnly:  *available,
		Page:           *page,
		PerPage:        *limit,
	})
	if err != nil {
		return a.handleError(*human, err)
	}
	if *human {
		writeHumanSearch(a.stdout, res)
		return ExitOK
	}
	return a.emitJSON(res)
}

func (a *App) runShow(args []string) int {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultTimeout, "HTTP timeout")

	ordered, err := reorderFlags(args, map[string]bool{"human": true, "h": true, "help": true})
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve show <location-id> [--human] [--timeout 20s]")
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}
	if fs.NArg() != 1 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "show requires exactly one location identifier"})
		return ExitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	loc, err := a.client.Location(ctx, fs.Arg(0))
	if err != nil {
		return a.handleError(*human, err)
	}
	if *human {
		writeHumanLocation(a.stdout, loc)
		return ExitOK
	}
	return a.emitJSON(loc)
}

func (a *App) runRoute(args []string) int {
	fs := flag.NewFlagSet("route", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	from := fs.String("from", "", "origin as 'lat,lon' or Spanish city name (required)")
	to := fs.String("to", "", "destination as 'lat,lon' or Spanish city name (required)")
	battery := fs.Float64("battery", 60, "battery capacity in kWh")
	maxPower := fs.Float64("max-power", 100, "vehicle max charging power in kW")
	consumption := fs.Float64("consumption", 20, "vehicle consumption in kWh/100km")
	socOrigin := fs.Float64("soc-origin", 100, "starting battery percentage")
	socDest := fs.Float64("soc-dest", 10, "minimum battery percentage at destination")
	socMin := fs.Float64("soc-min", 15, "minimum battery percentage at charging stops")
	socMax := fs.Float64("soc-max", 80, "target battery percentage when leaving charging stops")
	stopRadius := fs.Float64("stop-radius", 1000, "search radius along route in meters")
	connector := fs.String("connector", "", "comma-separated connector codes or aliases")
	minPower := fs.Float64("min-power", 0, "minimum charger power in kW")
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultRouteTimeout, "HTTP timeout")

	boolFlags := map[string]bool{"human": true, "h": true, "help": true}
	ordered, err := reorderFlags(args, boolFlags)
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			a.printRouteHelp()
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("route takes no positional arguments (got %v)", fs.Args())})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}

	if *from == "" || *to == "" {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "both --from and --to are required"})
		return ExitUsage
	}
	origin, err := ResolvePoint(*from)
	if err != nil {
		return a.handleError(*human, err)
	}
	dest, err := ResolvePoint(*to)
	if err != nil {
		return a.handleError(*human, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	// Always pass explicit pointers from CLI (CLI flags carry real defaults,
	// so explicit 0 or negative values are preserved and validated strictly).
	plan, err := a.client.PlanRoute(ctx, reve.RouteRequest{
		Origin:             origin,
		Destination:        dest,
		BatteryCapacityKWh: reve.Float64Ptr(*battery),
		MaxPowerKW:         reve.Float64Ptr(*maxPower),
		ConsumptionKWh100:  reve.Float64Ptr(*consumption),
		SOCOrigin:          reve.Float64Ptr(*socOrigin),
		SOCDestination:     reve.Float64Ptr(*socDest),
		SOCMin:             reve.Float64Ptr(*socMin),
		SOCMax:             reve.Float64Ptr(*socMax),
		StopRadiusMeters:   reve.Float64Ptr(*stopRadius),
		ConnectorTypes:     splitCSV(*connector),
		PowerMinKW:         *minPower,
	})
	if err != nil {
		return a.handleError(*human, err)
	}
	if *human {
		writeHumanRoute(a.stdout, plan)
		return ExitOK
	}
	return a.emitJSON(plan)
}

func (a *App) runCPOs(args []string) int {
	fs := flag.NewFlagSet("cpos", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	page := fs.Int("page", 1, "page number")
	limit := fs.Int("limit", 20, "results per page (max 100)")
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultTimeout, "HTTP timeout")

	ordered, err := reorderFlags(args, map[string]bool{"human": true, "h": true, "help": true})
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve cpos [--page 1] [--limit 20] [--timeout 20s] [--human]")
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("cpos takes no positional arguments (got %v)", fs.Args())})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	list, err := a.client.Operators(ctx, *page, *limit)
	if err != nil {
		return a.handleError(*human, err)
	}
	if *human {
		writeHumanCPOs(a.stdout, list)
		return ExitOK
	}
	return a.emitJSON(list)
}

func (a *App) runCatalog(args []string) int {
	fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	human := fs.Bool("human", false, "human-readable output")
	timeout := fs.Duration("timeout", reve.DefaultTimeout, "HTTP timeout")

	ordered, err := reorderFlags(args, map[string]bool{"human": true, "h": true, "help": true})
	if err != nil {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if err := fs.Parse(ordered); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve catalog <connectors|facilities|payments|route-defaults> [--timeout 20s] [--human]")
			return ExitOK
		}
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if !a.validateTimeout(*timeout, *human) {
		return ExitUsage
	}
	if fs.NArg() != 1 {
		a.writeError(*human, ErrorDetail{Code: "invalid_usage", Message: "specify one catalog: connectors, facilities, payments, or route-defaults"})
		return ExitUsage
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	switch strings.ToLower(fs.Arg(0)) {
	case "connectors":
		items, err := a.client.ConnectorTypes(ctx)
		if err != nil {
			return a.handleError(*human, err)
		}
		if *human {
			writeHumanCatalog(a.stdout, items)
			return ExitOK
		}
		return a.emitJSON(items)
	case "facilities":
		items, err := a.client.Facilities(ctx)
		if err != nil {
			return a.handleError(*human, err)
		}
		if *human {
			writeHumanCatalog(a.stdout, items)
			return ExitOK
		}
		return a.emitJSON(items)
	case "payments":
		items, err := a.client.PaymentMethods(ctx)
		if err != nil {
			return a.handleError(*human, err)
		}
		if *human {
			writeHumanCatalog(a.stdout, items)
			return ExitOK
		}
		return a.emitJSON(items)
	case "route-defaults":
		defs, err := a.client.RouteDefaults(ctx)
		if err != nil {
			return a.handleError(*human, err)
		}
		if *human {
			writeHumanRouteDefaults(a.stdout, defs)
			return ExitOK
		}
		return a.emitJSON(defs)
	default:
		a.writeError(*human, ErrorDetail{
			Code:    "invalid_usage",
			Message: fmt.Sprintf("unknown catalog %q (allowed: connectors, facilities, payments, route-defaults)", fs.Arg(0)),
		})
		return ExitUsage
	}
}

func (a *App) runMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(a.stdout, "Usage: reve mcp\n\nStarts a read-only Model Context Protocol (MCP) server over stdio.")
			return ExitOK
		}
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: err.Error()})
		return ExitUsage
	}
	if fs.NArg() > 0 {
		a.writeError(false, ErrorDetail{Code: "invalid_usage", Message: fmt.Sprintf("mcp takes no positional arguments (got %v)", fs.Args())})
		return ExitUsage
	}
	if a.mcpRunner == nil {
		a.writeError(false, ErrorDetail{Code: "not_configured", Message: "MCP server is not wired"})
		return ExitError
	}
	if err := a.mcpRunner(context.Background(), a.client, a.version.Version, a.stdin, a.stdout, a.stderr); err != nil {
		a.writeError(false, ErrorDetail{Code: "mcp_error", Message: err.Error()})
		return ExitError
	}
	return ExitOK
}

func (a *App) emitJSON(v any) int {
	if err := writeJSON(a.stdout, v); err != nil {
		a.writeError(false, ErrorDetail{Code: "io_error", Message: err.Error()})
		return ExitError
	}
	return ExitOK
}

func (a *App) handleError(human bool, err error) int {
	var nf *reve.NotFoundError
	var nre *reve.NoRouteError
	var ve *reve.ValidationError
	var ue *reve.UpstreamError

	switch {
	case errors.As(err, &nf):
		a.writeError(human, ErrorDetail{Code: "not_found", Message: nf.Error(), HTTPStatus: 404})
		return ExitNotFound
	case errors.As(err, &nre):
		a.writeError(human, ErrorDetail{Code: "no_route", Message: nre.Error()})
		return ExitNotFound
	case errors.As(err, &ve):
		a.writeError(human, ErrorDetail{Code: "invalid_usage", Message: ve.Error()})
		return ExitUsage
	case errors.As(err, &ue):
		a.writeError(human, ErrorDetail{Code: "upstream_error", Message: ue.Error(), HTTPStatus: ue.StatusCode})
		return ExitError
	default:
		a.writeError(human, ErrorDetail{Code: "error", Message: err.Error()})
		return ExitError
	}
}

func (a *App) writeError(human bool, detail ErrorDetail) {
	if human {
		fmt.Fprintf(a.stderr, "error [%s]: %s\n", sanitizeTerminal(detail.Code), sanitizeTerminal(detail.Message))
		return
	}
	_ = writeJSON(a.stderr, ErrorEnvelope{Error: detail})
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func looksLikeNegativeNumber(s string) bool {
	if len(s) < 2 || s[0] != '-' {
		return false
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// reorderFlags moves flags ahead of positional arguments while:
//   - consuming `--` cleanly so `show ID --` does not keep `--` as a positional;
//   - rejecting missing option values (e.g. `--connector --available`) while still
//     allowing negative numbers like `--lon -3.7038`.
func reorderFlags(args []string, boolFlags map[string]bool) ([]string, error) {
	var flags, positionals []string
	hasTerminator := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			hasTerminator = true
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" && !looksLikeNegativeNumber(arg) {
			flags = append(flags, arg)
			if !strings.Contains(arg, "=") {
				name := strings.TrimLeft(arg, "-")
				if !boolFlags[name] {
					if i+1 >= len(args) {
						return nil, fmt.Errorf("flag %s requires a value", arg)
					}
					next := args[i+1]
					if strings.HasPrefix(next, "-") && next != "-" && !looksLikeNegativeNumber(next) {
						return nil, fmt.Errorf("flag %s requires a value (got flag %s)", arg, next)
					}
					i++
					flags = append(flags, next)
				}
			}
			continue
		}
		positionals = append(positionals, arg)
	}
	out := append([]string{}, flags...)
	if hasTerminator || len(positionals) > 0 {
		if hasTerminator {
			out = append(out, "--")
		}
		out = append(out, positionals...)
	}
	return out, nil
}

func (a *App) printRootHelp() {
	fmt.Fprint(a.stdout, `reve - JSON-first CLI and read-only stdio MCP server for Spain's REVE EV charging network (MITECO)

Usage:
  reve <command> [flags] [arguments]

Commands:
  stats                 National EV network counts (operators, locations, chargers, connectors)
  near                  Find EV chargers near coordinates or a Spanish city (sorted within page)
  box                   Find EV chargers within an explicit lat/lon bounding box
  show <location-id>    Show full EVSE, connector, tariff, and opening-hours detail
  route                 Plan an EV trip across Spain with charging stops, times, and cost
  cpos                  List charge point operators (paginated)
  catalog <name>        List official catalogs (connectors, facilities, payments, route-defaults)
  mcp                   Start the read-only MCP server over stdio
  version               Print build version info
  help                  Show this help message

Exit codes:
  0  Success
  1  Network, upstream HTTP, or runtime error
  2  Invalid flags, missing arguments, or invalid coordinates
  3  Location not found (HTTP 404) or no feasible EV route

Note: Boolean flags use Go syntax (--flag or --flag=false).
Run 'reve <command> --help' for command-specific flags.
`)
}

func (a *App) printNearHelp() {
	fmt.Fprint(a.stdout, `Usage: reve near [flags]

Find EV charging stations near coordinates or a major Spanish city.
Note: REVE paginates upstream before client-side distance sorting and --available filtering.

Flags:
  --lat <float> --lon <float>  Center coordinates
  --at <lat,lon>               Center coordinates as a single pair
  --city <name>                Major Spanish city center (madrid, barcelona, valencia, sevilla, bilbao...)
  --radius <meters>            Search radius in meters, 1-200000 (default: 3000)
  --connector <csv>            Connector codes or aliases (ccs, type2, chademo, schuko)
  --min-power <kW>             Minimum connector power in kW
  --max-power <kW>             Maximum connector power in kW
  --facility <csv>             Facility codes (e.g. CAFE,PARKING_LOT)
  --payment <csv>              Payment method codes (e.g. RFID_READER)
  --available                  Only keep stations with an AVAILABLE EVSE matching connector/power filters
  --page <n> --limit <n>       Upstream pagination (default: page 1, limit 20, max 100)
  --timeout <duration>         HTTP timeout (default: 20s)
  --human                      Human-readable output instead of JSON
`)
}

func (a *App) printRouteHelp() {
	fmt.Fprint(a.stdout, `Usage: reve route --from <lat,lon|city> --to <lat,lon|city> [flags]

Plan an EV trip across Spain using REVE's official route planner.

Flags:
  --from <lat,lon|city>   Origin (required)
  --to <lat,lon|city>     Destination (required)
  --battery <kWh>         Battery capacity in kWh (default: 60)
  --max-power <kW>        Vehicle max charging power in kW (default: 100)
  --consumption <kWh/100> Consumption in kWh/100km (default: 20)
  --soc-origin <%>        Starting SoC % (default: 100)
  --soc-dest <%>          Minimum destination SoC % (default: 10)
  --soc-min <%>           Minimum SoC % at stops (default: 15)
  --soc-max <%>           Target departure SoC % at stops (default: 80)
  --stop-radius <meters>  Search radius along route (default: 1000)
  --connector <csv>       Connector filter (e.g. ccs)
  --min-power <kW>        Minimum charger power in kW
  --timeout <duration>    HTTP timeout (default: 45s)
  --human                 Human-readable output instead of JSON
`)
}
