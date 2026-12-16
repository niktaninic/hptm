package routing

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// place z wyszukiwarki.
type Place struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Lat         float64 `json:"lat"`
	Lon         float64 `json:"lon"`
	// postój w tym punkcie (sekundy) i jego rodzaj (fuel, break, ...) - z edytora jazdy.
	StopS float64 `json:"stop_s,omitempty"`
	Kind  string  `json:"kind,omitempty"`
}

// Nominatim - OSM, max 1 zapytanie na sekundę (pilnujemy tu), wyniki i tak idą przez pamięć podręczną.
type Nominatim struct {
	URL string // https://nominatim.openstreetmap.org

	mu   sync.Mutex
	last time.Time
}

var coordsRe = regexp.MustCompile(`^\s*(-?\d{1,2}(?:\.\d+)?)\s*[,; ]\s*(-?\d{1,3}(?:\.\d+)?)\s*$`)

// FromCoordinates - „52.23, 21.01” wpisane zamiast nazwy.
func FromCoordinates(q string) (Place, bool) {
	m := coordsRe.FindStringSubmatch(q)
	if m == nil {
		return Place{}, false
	}
	lat, _ := strconv.ParseFloat(m[1], 64)
	lon, _ := strconv.ParseFloat(m[2], 64)
	if lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return Place{}, false
	}
	return Place{Name: fmt.Sprintf("%.5f, %.5f", lat, lon), Lat: lat, Lon: lon}, true
}

func (n *Nominatim) Search(ctx context.Context, q string) ([]Place, error) {
	if p, ok := FromCoordinates(q); ok {
		return []Place{p}, nil
	}
	n.mu.Lock()
	if d := time.Until(n.last.Add(1100 * time.Millisecond)); d > 0 {
		time.Sleep(d)
	}
	n.last = time.Now()
	n.mu.Unlock()

	var r []struct {
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
	}
	u := n.URL + "/search?format=jsonv2&limit=8&q=" + url.QueryEscape(q)
	if err := getJSON(ctx, u, &r); err != nil {
		return nil, err
	}
	out := make([]Place, 0, len(r))
	for _, x := range r {
		lat, e1 := strconv.ParseFloat(x.Lat, 64)
		lon, e2 := strconv.ParseFloat(x.Lon, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		name := x.Name
		if name == "" {
			name, _, _ = strings.Cut(x.DisplayName, ",")
		}
		out = append(out, Place{Name: name, Description: x.DisplayName, Lat: lat, Lon: lon})
	}
	return out, nil
}

// reverse - nazwa miejsca dla punktu kliknięta na mapie (ulica i miejscowość).
func (n *Nominatim) Reverse(ctx context.Context, lat, lon float64) (Place, error) {
	n.mu.Lock()
	if d := time.Until(n.last.Add(1100 * time.Millisecond)); d > 0 {
		time.Sleep(d)
	}
	n.last = time.Now()
	n.mu.Unlock()

	var r struct {
		Name        string            `json:"name"`
		DisplayName string            `json:"display_name"`
		Address     map[string]string `json:"address"`
	}
	u := fmt.Sprintf("%s/reverse?format=jsonv2&zoom=17&lat=%.6f&lon=%.6f", n.URL, lat, lon)
	if err := getJSON(ctx, u, &r); err != nil {
		return Place{}, err
	}
	a := r.Address
	first := func(keys ...string) string {
		for _, k := range keys {
			if a[k] != "" {
				return a[k]
			}
		}
		return ""
	}
	street := first("road", "pedestrian", "footway", "path")
	if street != "" && a["house_number"] != "" {
		street += " " + a["house_number"]
	}
	town := first("city", "town", "village", "hamlet", "suburb")
	name := r.Name
	switch {
	case name != "" && town != "" && name != town:
		name += ", " + town
	case name == "" && street != "" && town != "":
		name = street + ", " + town
	case name == "":
		name = first("road", "city", "town", "village")
	}
	if name == "" {
		name = fmt.Sprintf("%.5f, %.5f", lat, lon)
	}
	return Place{Name: name, Description: r.DisplayName, Lat: lat, Lon: lon}, nil
}
