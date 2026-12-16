// package routing - trasa z routera (GraphHopper, Valhalla) i geokodowanie (Nominatim), z pamięcią podręczną.
package routing

import "hptm/server/engine"

// decodePolyline - format Google/Valhalla; precyzja 6 dla Valhalli, 5 dla GraphHoppera.
func decodePolyline(s string, precision int) []engine.Point {
	scale := 1.0
	for range precision {
		scale *= 10
	}
	var out []engine.Point
	lat, lon := 0, 0
	i := 0
	for i < len(s) {
		var d [2]int
		for k := range 2 {
			sh, res := 0, 0
			for i < len(s) {
				b := int(s[i]) - 63
				i++
				res |= (b & 0x1f) << sh
				sh += 5
				if b < 0x20 {
					break
				}
			}
			if res&1 != 0 {
				d[k] = ^(res >> 1)
			} else {
				d[k] = res >> 1
			}
		}
		lat += d[0]
		lon += d[1]
		out = append(out, engine.Point{Lat: float64(lat) / scale, Lon: float64(lon) / scale})
	}
	return out
}

func encodePolyline(p []engine.Point, precision int) string {
	scale := 1.0
	for range precision {
		scale *= 10
	}
	var b []byte
	pl, pn := 0, 0
	enc := func(v int) {
		v <<= 1
		if v < 0 {
			v = ^v
		}
		for v >= 0x20 {
			b = append(b, byte((0x20|(v&0x1f))+63))
			v >>= 5
		}
		b = append(b, byte(v+63))
	}
	for _, q := range p {
		la := int(roundHalf(q.Lat * scale))
		lo := int(roundHalf(q.Lon * scale))
		enc(la - pl)
		enc(lo - pn)
		pl, pn = la, lo
	}
	return string(b)
}

func roundHalf(x float64) float64 {
	if x < 0 {
		return -float64(int(-x + 0.5))
	}
	return float64(int(x + 0.5))
}
