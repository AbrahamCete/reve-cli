# reve-cli

JSON-first command-line tool and read-only stdio MCP server for Spain's official **REVE** EV charging network ([mapareve.es](https://www.mapareve.es) / MITECO RIPREE).

- **Zero external dependencies**: written in pure Go standard library (`CGO_ENABLED=0` static binary).
- **100% public & keyless**: live OCPI charger availability, power (kW), tariffs (EUR/kWh incl. VAT), operators, and official EV route planning with charging stops across Spain — no account, no cookies, no local storage.
- **Agent-ready**: JSON on `stdout`, structured JSON errors on `stderr`, stable exit codes, and a built-in `reve mcp` stdio server with 6 read-only tools.

> **Unofficial client**: `reve-cli` is not affiliated with or endorsed by MITECO or Red Eléctrica / REVE. It queries the public frontend API at `https://www.mapareve.es/api/public/v1` (not documented as a stable SLA API; may change without notice). Data originates from RIPREE and OCPI charge point operators (CPOs).

## Installation

### Install with Go (Go 1.24+)

```sh
go install github.com/AbrahamCete/reve-cli/cmd/reve@latest
```

Or build from source:

```sh
git clone https://github.com/AbrahamCete/reve-cli.git
cd reve-cli
go build -o reve ./cmd/reve
```

## Usage

### National network statistics

```sh
reve stats
reve stats --human
```

### Find nearby EV chargers (sorted by distance)

```sh
reve near --city madrid --connector ccs --min-power 150 --available --limit 5 --human
reve near --at 41.3874,2.1686 --radius 2000 --connector type2
reve near --lat 39.4699 --lon -0.3763 --radius 5000 --facility CAFE
```

Friendly connector aliases supported: `ccs` / `ccs2` → `IEC_62196_T2_COMBO`, `type2` / `mennekes` → `IEC_62196_T2`, `chademo` → `CHADEMO`, `schuko` → `DOMESTIC_F`, plus any official OCPI connector code.

### Search an explicit bounding box

```sh
reve box --ne 40.50,-3.55 --sw 40.30,-3.85 --connector ccs --min-power 150 --limit 10
```

### Inspect one station (EVSEs, connectors, tariffs, opening hours)

```sh
reve show <location-uuid>
reve show <location-uuid> --human
```

### Plan an EV trip across Spain with charging stops

```sh
reve route --from madrid --to valencia --human
reve route --from 40.4168,-3.7038 --to 41.3874,2.1686 --battery 64 --consumption 18 --max-power 150 --connector ccs
```

### Operators & official catalogs

```sh
reve cpos --page 1 --limit 20 --human
reve catalog connectors --human
reve catalog facilities --human
reve catalog payments --human
reve catalog route-defaults
```

## Stable Exit Codes

| Code | Meaning |
|---|---|
| `0` | Success |
| `1` | Network, upstream HTTP, response contract, or runtime error |
| `2` | Invalid flags, missing required arguments, or invalid coordinates |
| `3` | Location not found (`HTTP 404`) or no feasible EV route found |

## MCP Server (`reve mcp`)

`reve mcp` serves a strictly **read-only** Model Context Protocol server over `stdio` (newline-delimited JSON-RPC 2.0):

```json
{
  "mcpServers": {
    "reve": {
      "command": "reve",
      "args": ["mcp"]
    }
  }
}
```

All 6 exposed tools declare `readOnlyHint: true`, `destructiveHint: false`, `idempotentHint: true`, and `openWorldHint: true`:

| Tool | Description |
|---|---|
| `reve_stats` | National EV charging counts (operators, locations, chargers, connectors, OCPI live totals) |
| `reve_search_locations` | Search chargers around `(latitude, longitude, radius_meters)` or inside a bounding box with connector/power/facility/payment/availability filters |
| `reve_location_detail` | Full EVSE, connector, live status, tariff, and opening-hours detail for one `location_id` |
| `reve_plan_route` | Official EV trip planner returning duration, energy consumed, arrival SoC, estimated cost, and charging stops |
| `reve_list_operators` | Paginated list of Spanish charge point operators (CPOs) |
| `reve_catalogs` | Reference catalogs (`connectors`, `facilities`, `payments`, `route-defaults`) |

## Privacy, Limits, and Caveats

- **No account, credentials, or telemetry**: nothing is stored on disk; `reve-cli` only talks to `https://www.mapareve.es/api/public/v1` (or `REVE_BASE_URL` if overridden) and blocks cross-origin and HTTPS→HTTP downgrade redirects.
- **Page-local filtering and sorting**: REVE paginates upstream before `reve-cli` applies strict radius filtering, distance sorting, and `--available` (which requires an `AVAILABLE` EVSE that also matches `--connector` / `--min-power`). Check `has_more_pages` and `pagination` or increase `--limit` (up to `100`).
- **Tariffs & hours**: `min_energy_price_eur_kwh` is a EUR lower bound across reported ENERGY components (marked `conditional_price: true` when time/day/restriction rules or multiple tiers apply; components missing VAT never fabricate tax-inclusive prices). `open_24x7` is omitted when search records do not include `opening_times`.
- **No fabricated zeros**: `stats` fails with `upstream_error` (exit `1`) if any of the four expected REVE metrics is missing; `route` omits null `cost_eur` and null stop coordinates instead of coercing them to `0` or `{0, 0}`, and returns `no_route` (exit `3`) when a route between distinct points (>50 m) is empty or infeasible.
- **No silent remote override**: `REVE_BASE_URL` is strictly limited to loopback hosts (`localhost`, `127.0.0.1`, `::1`) for local mock testing.
- **Data freshness**: live availability (`AVAILABLE`, `CHARGING`, `OUTOFORDER`) and tariffs depend on each OCPI operator; `reve-cli` surfaces `status_updated_at` and never guarantees physical charger availability.
- **Polite retries**: retries at most once on transient `5xx`/network errors within remaining timeout budget and **stops immediately without retrying** on HTTP `403` or `429`. Never bypasses CAPTCHAs or WAF challenges.
- **Attribution**: data originates from REVE / MITECO (RIPREE) and participating charge point operators.

## Development & Tests

Offline deterministic suite (zero network calls):

```sh
go test -race -count=1 ./...
go vet ./...
```

Live integration tests against `https://www.mapareve.es/api/public/v1`:

```sh
REVE_LIVE=1 go test -v ./internal/reve -run TestClientLive
```

## License

MIT — see [LICENSE](LICENSE).
