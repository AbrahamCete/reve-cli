# reve-cli

[reve-cli](https://github.com/AbrahamCete/reve-cli), de AbrahamCete (MIT): consulta de los puntos de recarga de
vehículos eléctricos en España desde la terminal a partir del Mapa REVE (MITECO / RIPREE), con salida JSON y códigos de
salida estables. Incluye estadísticas nacionales (`stats`), búsqueda por cercanía o caja (`near`, `box`), detalle con
conectores, disponibilidad OCPI y tarifas (`show`), planificador de rutas con paradas de carga (`route`), operadores
(`cpos`), catálogos (`catalog`) y servidor MCP (`mcp`). Es un binario de Go sin dependencias externas para Linux, macOS
y Windows; para usarla en local, sigue su README.

No necesita cuenta ni clave de API y no guarda sesiones, cookies ni ficheros en la máquina. Solo lee: ninguna orden
paga, reserva ni modifica nada. Tampoco instala servicios en segundo plano ni abre navegadores, ni intenta saltarse
CAPTCHAs o protecciones anti-bot. Opcionalmente lee `REVE_API_KEY` para enviar `x-api-key` si se apunta a la API
externa.

`reve mcp` sirve un servidor MCP por stdio con seis herramientas de solo lectura (`readOnlyHint: true`,
`destructiveHint: false`): `reve_stats`, `reve_search_locations`, `reve_location_detail`, `reve_plan_route`,
`reve_list_operators` y `reve_catalogs`. Un agente lo arranca en local con `{"command": "reve", "args": ["mcp"]}`.

## Límites y fuente de datos

- Usa el endpoint público del frontend `https://www.mapareve.es/api/public/v1`, que no está documentado como API pública
  estable y puede cambiar sin aviso.
- La disponibilidad en vivo (`AVAILABLE`, `CHARGING`, `OUTOFORDER`) y las tarifas dependen de cada operador OCPI; la CLI
  muestra `status_updated_at` para evitar presentar disponibilidad como garantizada.
- Ante errores transitorios `5xx`/red reintenta como máximo una vez; ante `403` o `429` se detiene inmediatamente sin
  reintentar.
- Los datos proceden de REVE / MITECO (RIPREE) y de los operadores de recarga (CPO).

## Solapes

No hay otro servidor de REVE ni de puntos de recarga de vehículos eléctricos en `packages/`.

## Al mover `upstream/`

`upstream/` tiene reve-cli en el último commit revisado. Lo que instala cada persona lo decide su README, así que
fusionar una PR que mueve `upstream/` no cambia nada para quien la usa. Al revisar un bump de Dependabot, comprueba
que `listTools()` en `internal/mcp/server.go` mantiene solo herramientas de solo lectura y que `go.mod` sigue sin
dependencias inesperadas.
