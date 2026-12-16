package engine

import "math"

const earthRadius = 6_371_000.0

func rad(d float64) float64 { return d * math.Pi / 180 }
func deg(r float64) float64 { return r * 180 / math.Pi }

// distance - metry między dwoma punktami (haversine).
func Distance(a, b Point) float64 {
	dLat := rad(b.Lat - a.Lat)
	dLon := rad(b.Lon - a.Lon)
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earthRadius * math.Asin(math.Min(1, math.Sqrt(h)))
}

// heading - stopnie 0-360 (0 = północ) z a do b.
func Heading(a, b Point) float64 {
	y := math.Sin(rad(b.Lon-a.Lon)) * math.Cos(rad(b.Lat))
	x := math.Cos(rad(a.Lat))*math.Sin(rad(b.Lat)) - math.Sin(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Cos(rad(b.Lon-a.Lon))
	return math.Mod(deg(math.Atan2(y, x))+360, 360)
}

// angleDiff - najkrótsza różnica kątów w stopniach, -180..180.
func angleDiff(a, b float64) float64 {
	d := math.Mod(b-a, 360)
	if d > 180 {
		d -= 360
	} else if d < -180 {
		d += 360
	}
	return d
}

// offset - punkt przesunięty o metry na wschód i północ (małe odległości).
func offset(p Point, east, north float64) Point {
	return Point{
		Lat: p.Lat + deg(north/earthRadius),
		Lon: p.Lon + deg(east/(earthRadius*math.Cos(rad(p.Lat)))),
		Alt: p.Alt,
	}
}

func lerp(a, b, f float64) float64 { return a + (b-a)*f }
