package routing

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"hptm/server/engine"
)

func TestPolylineRoundTrip(t *testing.T) {
	pp := []engine.Point{{Lat: 52.229768, Lon: 18.777637}, {Lat: 52.229753, Lon: 18.777626}, {Lat: 53.1, Lon: 22.04}}
	got := decodePolyline(encodePolyline(pp, 6), 6)
	if len(got) != 3 || got[2].Lat != 53.1 || got[0].Lon != 18.777637 {
		t.Fatalf("%v", got)
	}
}

func TestCoordinates(t *testing.T) {
	if p, ok := FromCoordinates("52.2297, 21.0122"); !ok || p.Lat != 52.2297 {
		t.Error("nie rozpoznał współrzędnych")
	}
	if _, ok := FromCoordinates("Warszawa"); ok {
		t.Error("Warszawa to nie współrzędne")
	}
}

// fakeValhalla: /route z zapisanej odpowiedzi, /trace_attributes - po jednej krawędzi na odcinek linii
func fakeValhalla(t *testing.T, calls *int) *httptest.Server {
	route, err := os.ReadFile("testdata/valhalla_route.json")
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		switch r.URL.Path {
		case "/route":
			w.Write(route)
		case "/trace_attributes":
			var req struct {
				Poly string `json:"encoded_polyline"`
			}
			b, _ := io.ReadAll(r.Body)
			json.Unmarshal(b, &req)
			n := len(decodePolyline(req.Poly, 6))
			var edges []map[string]any
			for i := 0; i < n-1; i++ {
				e := map[string]any{"begin_shape_index": i, "end_shape_index": i + 1, "road_class": "primary", "speed_limit": 50, "names": []string{"Testowa"}}
				if i == 10 {
					e["end_node"] = map[string]any{"traffic_signal": true}
				}
				if i == 20 {
					e["speed_limit"] = "unlimited"
				}
				edges = append(edges, e)
			}
			json.NewEncoder(w).Encode(map[string]any{"edges": edges})
		default:
			http.NotFound(w, r)
		}
	}))
}

type memCache struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (c *memCache) Get(k string, _ time.Duration) ([]byte, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, ok := c.m[k]
	return b, ok
}
func (c *memCache) Put(k, _ string, b []byte) { c.mu.Lock(); c.m[k] = b; c.mu.Unlock() }

func TestValhallaWithViaPointAndCache(t *testing.T) {
	calls := 0
	srv := fakeValhalla(t, &calls)
	defer srv.Close()
	r := &Router{Valhalla: &Valhalla{URL: srv.URL}, GH: &GraphHopper{}, Cache: &memCache{m: map[string][]byte{}}}
	pts := []engine.Point{{Lat: 52.2297, Lon: 21.0122}, {Lat: 54.0870, Lon: 18.79}, {Lat: 54.0985, Lon: 18.7905}}
	rt, err := r.Route(context.Background(), pts, "")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Source != "valhalla" || len(rt.Edges) != len(rt.Points)-1 {
		t.Fatalf("źródło %s, %d krawędzi na %d punktów", rt.Source, len(rt.Edges), len(rt.Points))
	}
	if !rt.Edges[10].Signal || rt.Edges[20].Limit != 0 || rt.Edges[0].Limit != 50 {
		t.Error("cechy krawędzi źle przeczytane")
	}
	if len(rt.Maneuvers) == 0 {
		t.Error("brak manewrów")
	}
	// drugi odcinek (leg) dołączony bez powtórzonego punktu
	for i := 1; i < len(rt.Points); i++ {
		if rt.Points[i] == rt.Points[i-1] {
			t.Fatalf("powtórzony punkt %d", i)
		}
	}
	before := calls
	if _, err := r.Route(context.Background(), pts, ""); err != nil || calls != before {
		t.Errorf("drugie zapytanie nie poszło z pamięci (zapytań %d → %d)", before, calls)
	}
	// i da się z tego policzyć jazdę
	p, _ := engine.ProfileByName("normal", nil)
	res, err := engine.Simulate(rt, engine.Options{Profile: p, Seed: 1})
	if err != nil || res.Summary.LengthM < 2000 {
		t.Fatalf("symulacja: %v %+v", err, res.Summary)
	}
}

func TestGraphHopper(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "k" || !strings.HasSuffix(r.URL.Path, "/route") {
			http.Error(w, `{"message":"zły klucz"}`, 401)
			return
		}
		w.Write([]byte(`{"paths":[{"points":{"coordinates":[[18.70,54.00,10],[18.70,54.01,11],[18.70,54.02,12],[18.71,54.02,12]]},
		"instructions":[{"sign":0,"interval":[0,2]},{"sign":2,"interval":[2,3]},{"sign":4,"interval":[3,3]}],
		"details":{"max_speed":[[0,2,90],[2,3,null]],"road_class":[[0,1,"primary"],[1,3,"motorway"]],"street_name":[[0,3,"A1"]]}}]}`))
	}))
	defer srv.Close()
	rt, err := GraphHopper{URL: srv.URL, Key: "k"}.Route(context.Background(), []engine.Point{{Lat: 54, Lon: 18.7}, {Lat: 54.02, Lon: 18.71}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rt.Edges) != 3 || rt.Edges[0].Class != "primary" || rt.Edges[1].Class != "motorway" || rt.Edges[1].Limit != 90 || rt.Edges[2].Limit != 0 {
		t.Fatalf("%+v", rt.Edges)
	}
	if len(rt.Maneuvers) != 1 || rt.Maneuvers[0].Index != 2 || rt.Points[1].Alt != 11 {
		t.Fatalf("%+v %+v", rt.Maneuvers, rt.Points)
	}
	// zły klucz → router spada na Valhallę
	calls := 0
	v := fakeValhalla(t, &calls)
	defer v.Close()
	r := &Router{GH: &GraphHopper{URL: srv.URL, Key: "zly"}, Valhalla: &Valhalla{URL: v.URL}}
	rt, err = r.Route(context.Background(), []engine.Point{{Lat: 52.2297, Lon: 21.0122}, {Lat: 54.0870, Lon: 18.79}}, "")
	if err != nil || rt.Source != "valhalla" {
		t.Fatalf("zapas nie zadziałał: %v %s", err, rt.Source)
	}
}

// na żywo (HPTM_LIVE=1): prawdziwa Valhalla, Warszawa → Kraków.
func TestLiveValhalla(t *testing.T) {
	if os.Getenv("HPTM_LIVE") == "" {
		t.Skip("HPTM_LIVE=1 żeby odpytać prawdziwy serwer")
	}
	r := &Router{Valhalla: &Valhalla{URL: "https://valhalla1.openstreetmap.de"}}
	rt, err := r.Route(context.Background(), []engine.Point{{Lat: 52.2297, Lon: 21.0122}, {Lat: 50.0614, Lon: 19.9366}}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"calm", "normal", "crazy"} {
		p, _ := engine.ProfileByName(name, nil)
		res, err := engine.Simulate(rt, engine.Options{Profile: p, Seed: 1})
		if err != nil {
			t.Fatal(err)
		}
		s := res.Summary
		t.Logf("%-7s %.0f km · %s · vmax %.0f · średnio %.0f km/h · postoje %d · próbek %d",
			name, s.LengthM/1000, (time.Duration(s.DurationS) * time.Second).String(), s.VmaxKmh, s.AvgKmh, s.Stops, len(res.Ride.Samples.T))
	}
	// tam i z powrotem (zawracanie w punkcie pośrednim)
	back, err := r.Route(context.Background(), []engine.Point{{Lat: 52.2297, Lon: 21.0122}, {Lat: 54.0985, Lon: 18.7905}, {Lat: 52.2297, Lon: 21.0122}}, "")
	if err != nil {
		t.Fatal("powrót:", err)
	}
	t.Logf("powrót: %d punktów, %d krawędzi", len(back.Points), len(back.Edges))
}

func TestTomTomLiveFlow(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("key") != "k" {
			w.WriteHeader(403)
			return
		}
		w.Write([]byte(`{"flowSegmentData":{"currentSpeed":40,"freeFlowSpeed":80,"confidence":0.9}}`))
	}))
	defer srv.Close()
	var pts []engine.Point
	for i := 0; i <= 200; i++ { // ~22 km na północ
		pts = append(pts, engine.Point{Lat: 54 + float64(i)*0.001, Lon: 18.7})
	}
	rt := engine.Route{Points: pts}
	r := &Router{TomTom: &TomTom{URL: srv.URL, Key: "k"}}
	got := r.LiveFlow(context.Background(), rt, time.Now())
	if len(got) < 4 || got[0].Factor != 0.5 {
		t.Fatalf("ruch: %+v", got)
	}
	if later := r.LiveFlow(context.Background(), rt, time.Now().Add(3*time.Hour)); later != nil || calls != len(got) {
		t.Errorf("na później nie pyta TomTom: %v, zapytań %d", later, calls)
	}
}

func TestFuelAlong(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if !strings.Contains(r.Form.Get("data"), `"amenity"="fuel"`) {
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"elements":[
			{"type":"node","lat":54.05,"lon":18.7015,"tags":{"amenity":"fuel","brand":"Orlen","name":"Orlen"}},
			{"type":"way","center":{"lat":54.01,"lon":18.7},"tags":{"amenity":"fuel"}},
			{"type":"node","lat":54.02,"lon":18.75,"tags":{"amenity":"fuel","name":"Daleko"}}]}`))
	}))
	defer srv.Close()
	line := [][2]float64{{54.0, 18.7}, {54.03, 18.7}, {54.06, 18.7}}
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(504) }))
	defer busy.Close()
	st, err := (&Overpass{URLs: []string{busy.URL, srv.URL}}).FuelAlong(context.Background(), line)
	if err != nil {
		t.Fatal(err)
	}
	if len(st) != 2 || st[0].Name != "stacja paliw" || st[1].Brand != "Orlen" || st[1].Km < 5 || st[1].Km > 6 {
		t.Fatalf("stacje: %+v", st)
	}
}
