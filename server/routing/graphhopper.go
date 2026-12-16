package routing

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"

	"hptm/server/engine"
)

// GraphHopper - API z kluczem (GRAPHHOPPER_KEY). daje limity, klasy dróg, nazwy ulic, wysokość;
// świateł nie zna - tam postoje biorą się ze skrętów.
type GraphHopper struct {
	URL string // https://graphhopper.com/api/1
	Key string
}

type ghResponse struct {
	Paths []struct {
		Points struct {
			Coordinates [][]float64 `json:"coordinates"`
		} `json:"points"`
		Instructions []struct {
			Sign     int   `json:"sign"`
			Interval []int `json:"interval"`
		} `json:"instructions"`
		Details map[string][][]any `json:"details"`
	} `json:"paths"`
	Message string `json:"message"`
}

func (g GraphHopper) Route(ctx context.Context, points []engine.Point) (engine.Route, error) {
	if g.Key == "" {
		return engine.Route{}, errors.New("graphhopper: brak klucza")
	}
	pts := make([][2]float64, len(points))
	for i, p := range points {
		pts[i] = [2]float64{p.Lon, p.Lat}
	}
	var r ghResponse
	err := postJSON(ctx, g.URL+"/route?key="+url.QueryEscape(g.Key), map[string]any{
		"points": pts, "profile": "car", "locale": "pl",
		"points_encoded": false, "elevation": true, "instructions": true,
		"details": []string{"max_speed", "road_class", "street_name"},
	}, &r)
	if err != nil {
		return engine.Route{}, err
	}
	if len(r.Paths) == 0 {
		return engine.Route{}, fmt.Errorf("graphhopper: brak trasy %s", r.Message)
	}
	p := r.Paths[0]
	rt := engine.Route{Source: "graphhopper"}
	for _, c := range p.Points.Coordinates {
		if len(c) < 2 {
			continue
		}
		q := engine.Point{Lon: c[0], Lat: c[1]}
		if len(c) > 2 {
			q.Alt = c[2]
		}
		rt.Points = append(rt.Points, q)
	}
	if len(rt.Points) < 2 {
		return engine.Route{}, errors.New("graphhopper: za krótka trasa")
	}
	for _, in := range p.Instructions {
		if len(in.Interval) == 0 {
			continue
		}
		switch in.Sign {
		case -3, -2, -1, 1, 2, 3, -8, 8:
			rt.Maneuvers = append(rt.Maneuvers, engine.Maneuver{Index: in.Interval[0], Turn: true})
		case 6:
			rt.Maneuvers = append(rt.Maneuvers, engine.Maneuver{Index: in.Interval[0], Roundabout: true})
		}
	}

	// krawędzie: dzielimy trasę w każdym miejscu, gdzie zmienia się którykolwiek szczegół
	cuts := map[int]bool{0: true, len(rt.Points) - 1: true}
	for _, d := range p.Details {
		for _, w := range d {
			if len(w) >= 2 {
				cuts[int(number(w[0]))] = true
				cuts[int(number(w[1]))] = true
			}
		}
	}
	var idx []int
	for i := range cuts {
		if i >= 0 && i < len(rt.Points) {
			idx = append(idx, i)
		}
	}
	sort.Ints(idx)
	detail := func(name string, i int) any {
		for _, w := range p.Details[name] {
			if len(w) >= 3 && int(number(w[0])) <= i && i < int(number(w[1])) {
				return w[2]
			}
		}
		return nil
	}
	for k := 0; k+1 < len(idx); k++ {
		a := idx[k]
		e := engine.Edge{From: a, To: idx[k+1]}
		if v, ok := detail("max_speed", a).(float64); ok {
			e.Limit = int(v + 0.5)
		}
		if v, ok := detail("road_class", a).(string); ok {
			e.Class = v
		}
		if v, ok := detail("street_name", a).(string); ok {
			e.Name = v
		}
		rt.Edges = append(rt.Edges, e)
	}
	return rt, nil
}

func number(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return -1
}
