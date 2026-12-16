package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"hptm/server/engine"
)

// Overpass - stacje paliw z OpenStreetMap wzdłuż trasy. wysyłamy tylko linię trasy.
type Overpass struct {
	// URLs - serwery po kolei (publiczne bywają przeciążone: 502/504/429 → następna próba / następny serwer)
	URLs []string
}

// station - stacja przy trasie; km = gdzie mniej więcej na trasie (od startu), Off = ile metrów od linii.
type Station struct {
	Name  string  `json:"name"`
	Brand string  `json:"brand,omitempty"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Km    float64 `json:"km"`
	Off   float64 `json:"off"`
}

const (
	fuelRadius   = 250 // m od trasy
	fuelMaxVerts = 180 // tyle punktów linii idzie w zapytaniu (dłuższe trasy - rzadziej)
)

// FuelAlong - stacje paliw najwyżej fuelRadius od linii [[lat, lon], ...], posortowane wzdłuż trasy.
func (o *Overpass) FuelAlong(ctx context.Context, line [][2]float64) ([]Station, error) {
	if len(line) < 2 {
		return nil, nil
	}
	// rzadsza linia do zapytania (ale okrąg 250 m wokół co ~kilku km by nie wystarczył - dlatego „around” po linii)
	k := max(1, (len(line)+fuelMaxVerts-1)/fuelMaxVerts)
	var coords []string
	for i := 0; i < len(line); i += k {
		coords = append(coords, fmt.Sprintf("%.5f,%.5f", line[i][0], line[i][1]))
	}
	last := line[len(line)-1]
	coords = append(coords, fmt.Sprintf("%.5f,%.5f", last[0], last[1]))
	q := fmt.Sprintf(`[out:json][timeout:40];nwr["amenity"="fuel"](around:%d,%s);out center tags;`, fuelRadius, strings.Join(coords, ","))

	els, err := o.run(ctx, q)
	if err != nil {
		return nil, err
	}
	return stationsAlong(line, els), nil
}

// run - to samo zapytanie do wszystkich serwerów naraz, wygrywa pierwsza dobra odpowiedź (publiczne serwery
// miewają kolejkę na minutę albo leżą). każdy serwer z jedną powtórką przy przeciążeniu.
func (o *Overpass) run(ctx context.Context, q string) ([]element, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		els []element
		err error
	}
	ch := make(chan answer, len(o.URLs))
	for _, u := range o.URLs {
		go func(u string) {
			var last error
			for attempt := 0; attempt < 2; attempt++ {
				if attempt > 0 {
					select {
					case <-time.After(2 * time.Second):
					case <-ctx.Done():
						ch <- answer{err: ctx.Err()}
						return
					}
				}
				els, retry, err := o.query(ctx, u, q)
				if err == nil {
					ch <- answer{els: els}
					return
				}
				last = err
				if !retry {
					break
				}
			}
			ch <- answer{err: last}
		}(u)
	}
	var errs []string
	for range o.URLs {
		a := <-ch
		if a.err == nil {
			return a.els, nil
		}
		errs = append(errs, a.err.Error())
	}
	return nil, fmt.Errorf("overpass: %s", strings.Join(errs, "; "))
}

type element struct {
	Lat, Lon float64
	Center   *struct{ Lat, Lon float64 }
	Tags     map[string]string
}

// query - jedno zapytanie; retry = warto spróbować jeszcze raz (przeciążenie).
func (o *Overpass) query(ctx context.Context, u, q string) ([]element, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(url.Values{"data": {q}}.Encode()))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, true, err
	}
	switch {
	case resp.StatusCode == 429 || resp.StatusCode >= 500:
		return nil, true, fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	case resp.StatusCode/100 != 2:
		return nil, false, fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	}
	var r struct{ Elements []element }
	if err := json.Unmarshal(body, &r); err != nil {
		// zamiast JSON-a strona błędu (np. przekroczony czas) - inny serwer
		return nil, false, fmt.Errorf("%s: zła odpowiedź", req.URL.Host)
	}
	return r.Elements, false, nil
}

// alongLine - metry od startu w każdym punkcie linii.
func alongLine(line [][2]float64) []float64 {
	cum := make([]float64, len(line))
	for i := 1; i < len(line); i++ {
		cum[i] = cum[i-1] + engine.Distance(engine.Point{Lat: line[i-1][0], Lon: line[i-1][1]}, engine.Point{Lat: line[i][0], Lon: line[i][1]})
	}
	return cum
}

// project - rzut punktu na najbliższy odcinek linii (płasko, lokalnie - na kilometry wystarczy): km od startu i odległość w m.
func project(line [][2]float64, cum []float64, lat, lon float64) (km, off float64) {
	bestKm, bestD := 0.0, 1e18
	for i := 0; i+1 < len(line); i++ {
		a, b := line[i], line[i+1]
		kx := math.Cos(a[0] * math.Pi / 180)
		bx, by := (b[1]-a[1])*kx, b[0]-a[0]
		px, py := (lon-a[1])*kx, lat-a[0]
		// szybkie odrzucenie odcinków dalej niż ~2 km
		if math.Abs(py) > 0.02 && math.Abs(py-by) > 0.02 && (py > 0) == (py-by > 0) {
			continue
		}
		f := 0.0
		if l2 := bx*bx + by*by; l2 > 0 {
			f = math.Max(0, math.Min(1, (px*bx+py*by)/l2))
		}
		proj := engine.Point{Lat: a[0] + (b[0]-a[0])*f, Lon: a[1] + (b[1]-a[1])*f}
		if d := engine.Distance(proj, engine.Point{Lat: lat, Lon: lon}); d < bestD {
			bestD = d
			bestKm = (cum[i] + (cum[i+1]-cum[i])*f) / 1000
		}
	}
	return bestKm, bestD
}

func stationsAlong(line [][2]float64, elems []element) []Station {
	cum := alongLine(line)
	out := []Station{}
	for _, e := range elems {
		lat, lon := e.Lat, e.Lon
		if e.Center != nil {
			lat, lon = e.Center.Lat, e.Center.Lon
		}
		if lat == 0 && lon == 0 {
			continue
		}
		bestKm, bestD := project(line, cum, lat, lon)
		if bestD > 2*fuelRadius {
			continue // zapytanie szło po rzadszej linii - tu odsiewamy to, co naprawdę daleko
		}
		name := e.Tags["name"]
		brand := e.Tags["brand"]
		if name == "" {
			name = brand
		}
		if name == "" {
			name = "stacja paliw"
		}
		// ta sama stacja bywa w OSM i punktem, i obrysem - ta sama nazwa bliżej niż 150 m = jedna
		dup := false
		for _, x := range out {
			if x.Name == name && engine.Distance(engine.Point{Lat: x.Lat, Lon: x.Lon}, engine.Point{Lat: lat, Lon: lon}) < 150 {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		out = append(out, Station{Name: name, Brand: brand, Lat: lat, Lon: lon, Km: math.Round(bestKm*10) / 10, Off: math.Round(bestD)})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Km < out[b].Km })
	return out
}
