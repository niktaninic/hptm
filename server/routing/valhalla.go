package routing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"hptm/server/engine"
)

// Valhalla - the public FOSSGIS instance (no key). route from /route, road features (limits, classes,
// lights, junctions) from /trace_attributes on the same line.
type Valhalla struct {
	URL string // np. https://valhalla1.openstreetmap.de
}

const maxTracePoints = 8000 // trace_attributes is split into chunks so we don't hit server limits

type vRoute struct {
	Trip struct {
		Legs []struct {
			Shape     string `json:"shape"`
			Maneuvers []struct {
				Type       int `json:"type"`
				BeginShape int `json:"begin_shape_index"`
			} `json:"maneuvers"`
		} `json:"legs"`
	} `json:"trip"`
}

type vTrace struct {
	Shape string `json:"shape"`
	Edges []struct {
		SpeedLimit json.RawMessage `json:"speed_limit"` // a number, null or "unlimited"
		RoadClass  string          `json:"road_class"`
		Names      []string        `json:"names"`
		Begin      int             `json:"begin_shape_index"`
		End        int             `json:"end_shape_index"`
		EndNode    struct {
			TrafficSignal     bool `json:"traffic_signal"`
			IntersectingEdges []struct {
				Use          string `json:"use"`
				RoadClass    string `json:"road_class"`
				Driveability string `json:"driveability"`
			} `json:"intersecting_edges"`
		} `json:"end_node"`
	} `json:"edges"`
}

func (v Valhalla) Route(ctx context.Context, points []engine.Point) (engine.Route, error) {
	locs := make([]map[string]float64, len(points))
	for i, p := range points {
		locs[i] = map[string]float64{"lat": p.Lat, "lon": p.Lon}
	}
	var r vRoute
	err := postJSON(ctx, v.URL+"/route", map[string]any{
		"locations": locs, "costing": "auto",
		"directions_options": map[string]any{"language": "pl-PL", "units": "kilometers"},
	}, &r)
	if err != nil {
		return engine.Route{}, err
	}
	if len(r.Trip.Legs) == 0 {
		return engine.Route{}, errors.New("valhalla: no route")
	}

	rt := engine.Route{Source: "valhalla"}
	var legSpans [][2]int // [from, to] points of every leg between route points
	for k, leg := range r.Trip.Legs {
		pp := decodePolyline(leg.Shape, 6)
		off := 0
		if k > 0 {
			off = len(rt.Points) - 1
			pp = pp[1:]
		}
		rt.Points = append(rt.Points, pp...)
		legSpans = append(legSpans, [2]int{off, len(rt.Points) - 1})
		for _, m := range leg.Maneuvers {
			turn := m.Type >= 9 && m.Type <= 16
			roundabout := m.Type == 26
			if turn || roundabout {
				rt.Maneuvers = append(rt.Maneuvers, engine.Maneuver{Index: m.BeginShape + off, Turn: turn, Roundabout: roundabout})
			}
		}
	}
	if len(rt.Points) < 2 {
		return engine.Route{}, errors.New("valhalla: route too short")
	}

	// road features per leg (a u-turn at a via point breaks matching),
	// long legs in chunks overlapping by one point
	for _, sp := range legSpans {
		for start := sp[0]; start < sp[1]; start += maxTracePoints - 1 {
			end := min(sp[1], start+maxTracePoints-1)
			edges, err := v.attributes(ctx, rt.Points[start:end+1], start)
			if err != nil {
				return engine.Route{}, err
			}
			rt.Edges = append(rt.Edges, edges...)
		}
	}
	if len(rt.Edges) == 0 {
		return engine.Route{}, errors.New("valhalla: no road attributes")
	}
	return rt, nil
}

func limitFromJSON(r json.RawMessage) int {
	var n int
	if json.Unmarshal(r, &n) == nil {
		return n
	}
	return 0 // null, "unlimited" (german autobahns) - the profile decides
}

// attributes - edges for a chunk of the line; indexes shifted by off. exact edge_walk first,
// and if that fails - map matching (walk_or_snap) and carrying the indexes over to our line.
func (v Valhalla) attributes(ctx context.Context, pp []engine.Point, off int) ([]engine.Edge, error) {
	var t vTrace
	var err error
	for _, mode := range []string{"edge_walk", "walk_or_snap"} {
		t = vTrace{}
		err = postJSON(ctx, v.URL+"/trace_attributes", map[string]any{
			"encoded_polyline": encodePolyline(pp, 6),
			"shape_match":      mode,
			"costing":          "auto",
			"filters": map[string]any{"action": "include", "attributes": []string{
				"edge.speed_limit", "edge.road_class", "edge.names",
				"edge.begin_shape_index", "edge.end_shape_index", "shape",
				"node.traffic_signal", "node.intersecting_edge.use",
				"node.intersecting_edge.road_class", "node.intersecting_edge.driveability",
			}},
		}, &t)
		if err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("valhalla trace_attributes: %w", err)
	}
	// index in the shape Valhalla returned → index in our line
	mapIdx := func(i int) int { return i }
	if shape := decodePolyline(t.Shape, 6); t.Shape != "" && len(shape) != len(pp) {
		lookup := make([]int, len(shape))
		j := 0
		for i, q := range shape {
			// nearest point of our line, only moving forward (a 200-point window)
			best, bj := math.Inf(1), j
			for k := j; k < len(pp) && k < j+200; k++ {
				if d := engine.Distance(q, pp[k]); d < best {
					best, bj = d, k
				}
			}
			lookup[i], j = bj, bj
		}
		mapIdx = func(i int) int {
			if i < 0 {
				return 0
			}
			if i >= len(lookup) {
				return len(pp) - 1
			}
			return lookup[i]
		}
	}
	var out []engine.Edge
	for _, e := range t.Edges {
		k := engine.Edge{
			From: mapIdx(e.Begin) + off, To: mapIdx(e.End) + off,
			Class: e.RoadClass, Limit: limitFromJSON(e.SpeedLimit),
			Signal: e.EndNode.TrafficSignal,
		}
		if k.To <= k.From {
			continue
		}
		if len(e.Names) > 0 {
			k.Name = e.Names[0]
		}
		for _, ie := range e.EndNode.IntersectingEdges {
			if ie.Use == "road" && ie.Driveability != "" {
				k.Junction = true
			}
		}
		out = append(out, k)
	}
	return out, nil
}
