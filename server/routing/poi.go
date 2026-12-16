package routing

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"

	"hptm/server/engine"
)

// POI - znak albo urządzenie przy trasie (z OpenStreetMap): sygnalizacja, STOP, ustąp, przejście, przejazd kolejowy, fotoradar.
type POI struct {
	Kind string  `json:"kind"` // signal · stop · give_way · crossing · rail · camera
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Km   float64 `json:"km"`
	// fotoradar: ograniczenie (jeśli wpisane w OSM)
	MaxSpeed string `json:"maxspeed,omitempty"`
}

const (
	poiRadius = 30   // m od linii - węzły leżą na drodze, linia trasy bywa lekko obok
	poiChunk  = 3000 // m - trasa dzielona na kawałki, każdy to mały prostokąt w zapytaniu
	poiMax    = 3000
)

// poiQuery - suma małych prostokątów wzdłuż trasy (dużo szybsze w Overpass niż „around” po długiej linii).
func poiQuery(line [][2]float64) string {
	const pad = 0.0004 // ~45 m
	var b strings.Builder
	b.WriteString(`[out:json][timeout:60];(`)
	cum := alongLine(line)
	start := 0
	for start < len(line)-1 {
		end := start + 1
		for end < len(line)-1 && cum[end]-cum[start] < poiChunk {
			end++
		}
		s, w, n, e := 90.0, 180.0, -90.0, -180.0
		for _, p := range line[start : end+1] {
			s, n = math.Min(s, p[0]), math.Max(n, p[0])
			w, e = math.Min(w, p[1]), math.Max(e, p[1])
		}
		bb := fmt.Sprintf("(%.5f,%.5f,%.5f,%.5f)", s-pad, w-pad, n+pad, e+pad)
		b.WriteString(`node` + bb + `["highway"~"^(traffic_signals|stop|give_way|crossing|speed_camera)$"];`)
		b.WriteString(`node` + bb + `["railway"~"^(level_crossing|crossing)$"];`)
		start = end
	}
	b.WriteString(`);out;`)
	return b.String()
}

func poiKind(t map[string]string) string {
	switch {
	case t["highway"] == "traffic_signals" || t["crossing"] == "traffic_signals":
		return "signal"
	case t["railway"] == "level_crossing" || t["railway"] == "crossing":
		return "rail"
	case t["highway"] == "speed_camera" || t["enforcement"] == "maxspeed":
		return "camera"
	case t["highway"] == "stop":
		return "stop"
	case t["highway"] == "give_way":
		return "give_way"
	case t["highway"] == "crossing":
		return "crossing"
	}
	return ""
}

// POIAlong - znaki i urządzenia przy trasie, posortowane wzdłuż.
func (o *Overpass) POIAlong(ctx context.Context, line [][2]float64) ([]POI, error) {
	if len(line) < 2 {
		return nil, nil
	}
	q := poiQuery(line)
	els, err := o.run(ctx, q)
	if err != nil {
		return nil, err
	}
	return poiAlong(line, els), nil
}

func poiAlong(line [][2]float64, elems []element) []POI {
	cum := alongLine(line)
	out := []POI{}
	for _, e := range elems {
		kind := poiKind(e.Tags)
		if kind == "" || (e.Lat == 0 && e.Lon == 0) {
			continue
		}
		km, d := project(line, cum, e.Lat, e.Lon)
		if d > poiRadius {
			continue
		}
		out = append(out, POI{Kind: kind, Lat: e.Lat, Lon: e.Lon, Km: math.Round(km*100) / 100, MaxSpeed: e.Tags["maxspeed"]})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Km < out[b].Km })
	// jedno skrzyżowanie ze światłami ma w OSM kilka węzłów (każdy wlot) - zostaje jeden na ~40 m tego samego rodzaju
	var dedup []POI
	for _, p := range out {
		dup := false
		for j := len(dedup) - 1; j >= 0 && p.Km-dedup[j].Km < 0.06; j-- {
			if dedup[j].Kind == p.Kind && engine.Distance(engine.Point{Lat: dedup[j].Lat, Lon: dedup[j].Lon}, engine.Point{Lat: p.Lat, Lon: p.Lon}) < 40 {
				dup = true
				break
			}
		}
		if !dup {
			dedup = append(dedup, p)
		}
		if len(dedup) >= poiMax {
			break
		}
	}
	if dedup == nil {
		dedup = []POI{}
	}
	return dedup
}
