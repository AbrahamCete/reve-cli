package reve

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	earthRadiusMeters = 6371000.0
	minSearchRadiusM  = 1.0
	maxSearchRadiusM  = 200000.0 // 200 km safety cap
)

var connectorAliases = map[string]string{
	"CCS":      "IEC_62196_T2_COMBO",
	"CCS2":     "IEC_62196_T2_COMBO",
	"COMBO":    "IEC_62196_T2_COMBO",
	"COMBO2":   "IEC_62196_T2_COMBO",
	"TYPE2":    "IEC_62196_T2",
	"TIPO2":    "IEC_62196_T2",
	"MENNEKES": "IEC_62196_T2",
	"TYPE1":    "IEC_62196_T1",
	"TIPO1":    "IEC_62196_T1",
	"CHADEMO":  "CHADEMO",
	"SCHUKO":   "DOMESTIC_F",
	"TESLA":    "TESLA_S",
}

// NormalizeConnectorCode resolves friendly aliases (ccs, type2, chademo, schuko)
// into official OCPI connector standard codes.
func NormalizeConnectorCode(code string) string {
	cleaned := strings.ToUpper(strings.TrimSpace(code))
	if cleaned == "" {
		return ""
	}
	if mapped, ok := connectorAliases[cleaned]; ok {
		return mapped
	}
	return cleaned
}

// ValidatePoint verifies latitude and longitude bounds.
func ValidatePoint(lat, lon float64) error {
	if math.IsNaN(lat) || math.IsInf(lat, 0) || lat < -90 || lat > 90 {
		return &ValidationError{Field: "latitude", Message: fmt.Sprintf("%v must be between -90 and 90", lat)}
	}
	if math.IsNaN(lon) || math.IsInf(lon, 0) || lon < -180 || lon > 180 {
		return &ValidationError{Field: "longitude", Message: fmt.Sprintf("%v must be between -180 and 180", lon)}
	}
	return nil
}

// ParseCoord parses a "lat,lon" pair into a validated Point.
func ParseCoord(raw string) (Point, error) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 2 {
		return Point{}, &ValidationError{Field: "coordinates", Message: fmt.Sprintf("%q must be in 'lat,lon' format", raw)}
	}
	lat, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	if err != nil {
		return Point{}, &ValidationError{Field: "latitude", Message: fmt.Sprintf("invalid latitude in %q", raw)}
	}
	lon, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err != nil {
		return Point{}, &ValidationError{Field: "longitude", Message: fmt.Sprintf("invalid longitude in %q", raw)}
	}
	if err := ValidatePoint(lat, lon); err != nil {
		return Point{}, err
	}
	return Point{Lat: lat, Lon: lon}, nil
}

// BoundingBox computes a spherical WGS84 bounding box guaranteed to enclose
// all points within radiusMeters of (lat, lon).
func BoundingBox(lat, lon, radiusMeters float64) (BBox, error) {
	if err := ValidatePoint(lat, lon); err != nil {
		return BBox{}, err
	}
	if math.IsNaN(radiusMeters) || math.IsInf(radiusMeters, 0) || radiusMeters < minSearchRadiusM || radiusMeters > maxSearchRadiusM {
		return BBox{}, &ValidationError{
			Field:   "radius",
			Message: fmt.Sprintf("must be between %.0f and %.0f meters", minSearchRadiusM, maxSearchRadiusM),
		}
	}

	angDist := radiusMeters / earthRadiusMeters
	latRad := lat * math.Pi / 180.0
	lonRad := lon * math.Pi / 180.0

	minLat := latRad - angDist
	maxLat := latRad + angDist

	var minLon, maxLon float64
	if minLat <= -math.Pi/2 || maxLat >= math.Pi/2 {
		// Bounding box crosses a pole: enclose all longitudes.
		minLat = math.Max(minLat, -math.Pi/2)
		maxLat = math.Min(maxLat, math.Pi/2)
		minLon = -math.Pi
		maxLon = math.Pi
	} else {
		sinRatio := math.Sin(angDist) / math.Cos(latRad)
		if sinRatio >= 1.0 {
			minLon = -math.Pi
			maxLon = math.Pi
		} else {
			deltaLon := math.Asin(sinRatio)
			minLon = lonRad - deltaLon
			maxLon = lonRad + deltaLon
			if minLon < -math.Pi || maxLon > math.Pi {
				// Antimeridian wrap cannot be represented as one non-wrapping REVE box.
				return BBox{}, &ValidationError{
					Field:   "longitude",
					Message: "search radius crosses the antimeridian (±180°), which REVE single-box queries cannot represent",
				}
			}
		}
	}

	return BBox{
		LatNE: maxLat * 180.0 / math.Pi,
		LonNE: maxLon * 180.0 / math.Pi,
		LatSW: minLat * 180.0 / math.Pi,
		LonSW: minLon * 180.0 / math.Pi,
	}, nil
}

// HaversineMeters returns great-circle distance in meters between two coordinates.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	dLat := (lat2 - lat1) * math.Pi / 180.0
	dLon := (lon2 - lon1) * math.Pi / 180.0
	rLat1 := lat1 * math.Pi / 180.0
	rLat2 := lat2 * math.Pi / 180.0

	a := math.Sin(dLat/2)*math.Sin(dLat/2) +
		math.Cos(rLat1)*math.Cos(rLat2)*math.Sin(dLon/2)*math.Sin(dLon/2)
	// Clamp to [0, 1] so floating-point overshoot at antipodes never yields NaN.
	if a < 0 {
		a = 0
	} else if a > 1 {
		a = 1
	}
	c := 2 * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
	return earthRadiusMeters * c
}
