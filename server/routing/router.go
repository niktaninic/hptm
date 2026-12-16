package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"hptm/server/engine"
	"hptm/server/stats"
)

// cache - the cache (in PocketBase: the "cache" collection). key → JSON.
type Cache interface {
	Get(key string, maxAge time.Duration) ([]byte, bool)
	Put(key, kind string, data []byte)
}

// provider - Valhalla or GraphHopper.
type provider interface {
	Route(ctx context.Context, points []engine.Point) (engine.Route, error)
}

// router - GraphHopper (when there's a key), and if it fails or there's no key - Valhalla. results cached.
type Router struct {
	GH       *GraphHopper
	Valhalla *Valhalla
	Geo      *Nominatim
	TomTom   *TomTom
	Overpass *Overpass
	Cache    Cache
}

const (
	routeMaxAge   = 30 * 24 * time.Hour
	geocodeMaxAge = 90 * 24 * time.Hour
)

func pointsKey(source string, points []engine.Point) string {
	var b strings.Builder
	b.WriteString(source)
	for _, p := range points {
		fmt.Fprintf(&b, "|%.5f,%.5f", p.Lat, p.Lon)
	}
	h := sha256.Sum256([]byte(b.String()))
	return "route:" + hex.EncodeToString(h[:12])
}

// route - from cache or from a router. preferred source: "graphhopper", "valhalla" or "" (auto).
func (r *Router) Route(ctx context.Context, points []engine.Point, preferred string) (engine.Route, error) {
	if len(points) < 2 {
		return engine.Route{}, errors.New("needs at least 2 points")
	}
	type candidate struct {
		name string
		p    provider
	}
	var queue []candidate
	ghOK := r.GH != nil && r.GH.Key != ""
	if ghOK && preferred != "valhalla" {
		queue = append(queue, candidate{"graphhopper", r.GH})
	}
	if r.Valhalla != nil && (preferred != "graphhopper" || !ghOK) {
		queue = append(queue, candidate{"valhalla", r.Valhalla})
	}
	var errs []string
	for _, c := range queue {
		key := pointsKey(c.name, points)
		if r.Cache != nil {
			if b, ok := r.Cache.Get(key, routeMaxAge); ok {
				var rt engine.Route
				if json.Unmarshal(b, &rt) == nil && len(rt.Points) > 1 {
					stats.Cached(c.name)
					return rt, nil
				}
			}
		}
		rt, err := c.p.Route(ctx, points)
		if err != nil {
			log.Printf("route %s: %v", c.name, err)
			errs = append(errs, err.Error())
			continue
		}
		if r.Cache != nil {
			if b, err := json.Marshal(rt); err == nil {
				r.Cache.Put(key, "route", b)
			}
		}
		return rt, nil
	}
	return engine.Route{}, fmt.Errorf("couldn't find a route: %s", strings.Join(errs, "; "))
}

// search - geocoding with a cache.
func (r *Router) Search(ctx context.Context, q string) ([]Place, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, errors.New("empty query")
	}
	if p, ok := FromCoordinates(q); ok {
		return []Place{p}, nil
	}
	h := sha256.Sum256([]byte(strings.ToLower(q)))
	key := "geo:" + hex.EncodeToString(h[:12])
	if r.Cache != nil {
		if b, ok := r.Cache.Get(key, geocodeMaxAge); ok {
			var p []Place
			if json.Unmarshal(b, &p) == nil {
				stats.Cached("nominatim")
				return p, nil
			}
		}
	}
	p, err := r.Geo.Search(ctx, q)
	if err != nil {
		return nil, err
	}
	if r.Cache != nil && len(p) > 0 {
		if b, err := json.Marshal(p); err == nil {
			r.Cache.Put(key, "geocode", b)
		}
	}
	return p, nil
}

// reverse - a name for a point (cached; the point rounded to ~10 m). if the geocoder fails - just coordinates.
func (r *Router) Reverse(ctx context.Context, lat, lon float64) Place {
	key := fmt.Sprintf("rev:%.4f,%.4f", lat, lon)
	fallback := Place{Name: fmt.Sprintf("%.5f, %.5f", lat, lon), Lat: lat, Lon: lon}
	if r.Cache != nil {
		if b, ok := r.Cache.Get(key, geocodeMaxAge); ok {
			var p Place
			if json.Unmarshal(b, &p) == nil {
				stats.Cached("nominatim")
				p.Lat, p.Lon = lat, lon
				return p
			}
		}
	}
	if r.Geo == nil {
		return fallback
	}
	p, err := r.Geo.Reverse(ctx, lat, lon)
	if err != nil {
		return fallback
	}
	if r.Cache != nil {
		if b, err := json.Marshal(p); err == nil {
			r.Cache.Put(key, "geocode", b)
		}
	}
	return p
}

// FuelAlong - stations along a ride's line (cached for 30 days under the ride's key).
func (r *Router) FuelAlong(ctx context.Context, key string, line [][2]float64) ([]Station, error) {
	key = "fuel:" + key
	if r.Cache != nil {
		if b, ok := r.Cache.Get(key, routeMaxAge); ok {
			var s []Station
			if json.Unmarshal(b, &s) == nil {
				stats.Cached("overpass")
				return s, nil
			}
		}
	}
	if r.Overpass == nil {
		return nil, errors.New("no Overpass server")
	}
	s, err := r.Overpass.FuelAlong(ctx, line)
	if err != nil {
		return nil, err
	}
	if r.Cache != nil {
		if b, err := json.Marshal(s); err == nil {
			r.Cache.Put(key, "fuel", b)
		}
	}
	return s, nil
}

var (
	poiMu      sync.Mutex
	poiPending = map[string]chan struct{}{} // the same query in flight (background computing + the panel) - the second one waits for the first
)

// POIAlong - lights, signs, crossings and speed cameras along a ride (cached 30 days under the ride's key).
func (r *Router) POIAlong(ctx context.Context, key string, line [][2]float64) ([]POI, error) {
	key = "poi:" + key
	for {
		poiMu.Lock()
		wait, busy := poiPending[key]
		if !busy {
			done := make(chan struct{})
			poiPending[key] = done
			poiMu.Unlock()
			defer func() { poiMu.Lock(); delete(poiPending, key); poiMu.Unlock(); close(done) }()
			break
		}
		poiMu.Unlock()
		select {
		case <-wait: // the first one finished - the result (or error) is cached now, check again
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if r.Cache != nil {
			if b, ok := r.Cache.Get(key, routeMaxAge); ok {
				var p []POI
				if json.Unmarshal(b, &p) == nil {
					return p, nil
				}
			}
		}
	}
	if r.Cache != nil {
		if b, ok := r.Cache.Get(key, routeMaxAge); ok {
			var p []POI
			if json.Unmarshal(b, &p) == nil {
				stats.Cached("overpass")
				return p, nil
			}
		}
	}
	if r.Overpass == nil {
		return nil, errors.New("no Overpass server")
	}
	p, err := r.Overpass.POIAlong(ctx, line)
	if err != nil {
		return nil, err
	}
	if r.Cache != nil {
		if b, err := json.Marshal(p); err == nil {
			r.Cache.Put(key, "poi", b)
		}
	}
	return p, nil
}
