package cli

import (
	"fmt"
	"strings"

	"github.com/AbrahamCete/reve-cli/internal/reve"
)

// spanishCities provides convenience center coordinates for major Spanish cities.
var spanishCities = map[string]reve.Point{
	"madrid":                 {Lat: 40.4168, Lon: -3.7038},
	"barcelona":              {Lat: 41.3874, Lon: 2.1686},
	"valencia":               {Lat: 39.4699, Lon: -0.3763},
	"sevilla":                {Lat: 37.3891, Lon: -5.9845},
	"zaragoza":               {Lat: 41.6488, Lon: -0.8891},
	"malaga":                 {Lat: 36.7213, Lon: -4.4214},
	"murcia":                 {Lat: 37.9922, Lon: -1.1307},
	"palma":                  {Lat: 39.5696, Lon: 2.6502},
	"las palmas":             {Lat: 28.1235, Lon: -15.4363},
	"bilbao":                 {Lat: 43.2630, Lon: -2.9350},
	"alicante":               {Lat: 38.3452, Lon: -0.4810},
	"cordoba":                {Lat: 37.8882, Lon: -4.7794},
	"valladolid":             {Lat: 41.6523, Lon: -4.7245},
	"vigo":                   {Lat: 42.2406, Lon: -8.7207},
	"gijon":                  {Lat: 43.5322, Lon: -5.6611},
	"oviedo":                 {Lat: 43.3614, Lon: -5.8494},
	"a coruna":               {Lat: 43.3623, Lon: -8.4115},
	"coruna":                 {Lat: 43.3623, Lon: -8.4115},
	"granada":                {Lat: 37.1773, Lon: -3.5986},
	"vitoria":                {Lat: 42.8467, Lon: -2.6716},
	"san sebastian":          {Lat: 43.3183, Lon: -1.9812},
	"donostia":               {Lat: 43.3183, Lon: -1.9812},
	"pamplona":               {Lat: 42.8125, Lon: -1.6458},
	"santander":              {Lat: 43.4623, Lon: -3.8099},
	"tenerife":               {Lat: 28.4636, Lon: -16.2518},
	"santa cruz de tenerife": {Lat: 28.4636, Lon: -16.2518},
	"salamanca":              {Lat: 40.9701, Lon: -5.6635},
	"toledo":                 {Lat: 39.8628, Lon: -4.0273},
	"cadiz":                  {Lat: 36.5271, Lon: -6.2886},
	"tarragona":              {Lat: 41.1189, Lon: 1.2445},
}

func normalizeCityKey(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	replacer := strings.NewReplacer(
		"á", "a", "é", "e", "í", "i", "ó", "o", "ú", "u", "ü", "u", "ñ", "n",
		"-", " ", "_", " ",
	)
	return strings.Join(strings.Fields(replacer.Replace(s)), " ")
}

// ResolvePoint accepts either a "lat,lon" coordinate pair or a supported Spanish city name.
func ResolvePoint(input string) (reve.Point, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return reve.Point{}, &reve.ValidationError{Field: "point", Message: "must not be empty"}
	}
	if strings.Contains(trimmed, ",") {
		return reve.ParseCoord(trimmed)
	}
	key := normalizeCityKey(trimmed)
	if pt, ok := spanishCities[key]; ok {
		return pt, nil
	}
	return reve.Point{}, &reve.ValidationError{
		Field:   "location",
		Message: fmt.Sprintf("unknown city %q (pass 'lat,lon' coordinates or a supported Spanish city)", input),
	}
}
