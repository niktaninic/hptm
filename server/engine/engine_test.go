package engine

import (
	"encoding/json"
	"math"
	"testing"
	"time"
)

// straight - trasa na północ przez length metrów, punkty co 50 m, jedna klasa drogi.
func straight(length float64, class string, limit int) Route {
	start := Point{Lat: 54.0, Lon: 18.7}
	var pp []Point
	for s := 0.0; s <= length; s += 50 {
		pp = append(pp, offset(start, 0, s))
	}
	return Route{Points: pp, Edges: []Edge{{From: 0, To: len(pp) - 1, Class: class, Limit: limit, Name: "Testowa"}}, Source: "test"}
}

func profile(t *testing.T, n string) Profile {
	p, err := ProfileByName(n, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func checkPhysics(t *testing.T, r Result, p Profile) {
	t.Helper()
	s := r.Ride.Samples
	if s.V[0] != 0 || s.V[len(s.V)-1] != 0 {
		t.Errorf("start/koniec nie stoi: %v … %v", s.V[0], s.V[len(s.V)-1])
	}
	for i := 1; i < len(s.T); i++ {
		if s.T[i]-s.T[i-1] != 1 {
			t.Fatalf("krok czasu %v", s.T[i]-s.T[i-1])
		}
		dv := s.V[i] - s.V[i-1]
		if dv > p.Accel+0.05 {
			t.Errorf("za ostre przyspieszenie %.2f m/s² w %d s", dv, i)
		}
		if -dv > p.Brake+0.05 {
			t.Errorf("za ostre hamowanie %.2f m/s² w %d s", -dv, i)
		}
	}
	for _, col := range [][]float64{s.Lat, s.Lon, s.V, s.Heading, s.Accuracy, s.Alt} {
		if len(col) != len(s.T) {
			t.Fatal("kolumny różnej długości")
		}
	}
}

func TestNationalNormal(t *testing.T) {
	p := profile(t, "normal")
	r, err := Simulate(straight(5000, "primary", 90), Options{Profile: p, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	checkPhysics(t, r, p)
	vmax := r.Summary.VmaxKmh
	if vmax < 80 || vmax > 90*1.12*1.25 {
		t.Errorf("vmax %v km/h poza rozsądnym zakresem dla krajowej 90", vmax)
	}
	if math.Abs(r.Summary.LengthM-5000) > 10 {
		t.Errorf("długość %v", r.Summary.LengthM)
	}
}

func TestMotorwayCrazy(t *testing.T) {
	p := profile(t, "crazy")
	r, err := Simulate(straight(30000, "motorway", 140), Options{Profile: p, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	checkPhysics(t, r, p)
	// środek trasy: prędkość ok. 200-250 z wahaniami
	s := r.Ride.Samples
	avg := 0.0
	mid := s.V[len(s.V)/3 : 2*len(s.V)/3]
	for _, v := range mid {
		avg += v
	}
	avg = avg / float64(len(mid)) * 3.6
	if avg < 185 || avg > 265 {
		t.Errorf("średnia na autostradzie %v km/h, chciałem 200–250", avg)
	}
	t.Logf("autostrada: vmax %v, średnia w środku %.0f, czas %v s", r.Summary.VmaxKmh, avg, r.Summary.DurationS)
}

func TestRedLightStops(t *testing.T) {
	p := profile(t, "normal")
	p.RedChance = 1
	p.RedStop = Range{30, 30}
	rt := straight(2000, "secondary", 50)
	half := len(rt.Points) / 2
	rt.Edges = []Edge{
		{From: 0, To: half, Class: "secondary", Limit: 50, Signal: true},
		{From: half, To: len(rt.Points) - 1, Class: "secondary", Limit: 50},
	}
	r, err := Simulate(rt, Options{Profile: p, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	checkPhysics(t, r, p)
	still, longest := 0, 0
	for i, v := range r.Ride.Samples.V {
		if v < 0.1 && i > 0 && i < len(r.Ride.Samples.V)-5 {
			still++
			longest = max(longest, still)
		} else {
			still = 0
		}
	}
	if longest < 28 {
		t.Errorf("na światłach stał tylko %d s", longest)
	}
	if r.Summary.Stops != 1 {
		t.Errorf("postoje = %d", r.Summary.Stops)
	}
}

func TestTurnSlowsDown(t *testing.T) {
	p := profile(t, "normal")
	p.YieldChance = 0
	start := Point{Lat: 54.0, Lon: 18.7}
	var pp []Point
	for s := 0.0; s <= 1000; s += 25 { // na północ
		pp = append(pp, offset(start, 0, s))
	}
	corner := len(pp) - 1
	for s := 25.0; s <= 1000; s += 25 { // potem na wschód
		pp = append(pp, offset(start, s, 1000))
	}
	rt := Route{
		Points:    pp,
		Edges:     []Edge{{From: 0, To: corner, Class: "primary", Limit: 50}, {From: corner, To: len(pp) - 1, Class: "primary", Limit: 50}},
		Maneuvers: []Maneuver{{Index: corner, Turn: true}},
	}
	r, err := Simulate(rt, Options{Profile: p, Seed: 5, GPSNoise: -1})
	if err != nil {
		t.Fatal(err)
	}
	checkPhysics(t, r, p)
	s := r.Ride.Samples
	cp := pp[corner]
	best, bi := math.Inf(1), 0
	for i := range s.T {
		if d := Distance(cp, Point{Lat: s.Lat[i], Lon: s.Lon[i]}); d < best {
			best, bi = d, i
		}
	}
	if s.V[bi]*3.6 > 30 {
		t.Errorf("w skręcie %v km/h", s.V[bi]*3.6)
	}
	if h := s.Heading[len(s.Heading)-10]; h < 80 || h > 100 {
		t.Errorf("po skręcie kurs %v, chciałem ~90", h)
	}
}

func TestDeterministic(t *testing.T) {
	p := profile(t, "normal")
	a, _ := Simulate(straight(3000, "primary", 0), Options{Profile: p, Seed: 42})
	b, _ := Simulate(straight(3000, "primary", 0), Options{Profile: p, Seed: 42})
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	if string(ja) != string(jb) {
		t.Error("to samo ziarno, inny wynik")
	}
	c, _ := Simulate(straight(3000, "primary", 0), Options{Profile: p, Seed: 43})
	jc, _ := json.Marshal(c)
	if string(ja) == string(jc) {
		t.Error("inne ziarno, ten sam wynik")
	}
}

func TestJSONMatchesApp(t *testing.T) {
	r, _ := Simulate(straight(500, "residential", 30), Options{Profile: profile(t, "calm"), Seed: 1})
	b, _ := json.Marshal(r.Ride)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"version", "id", "name", "loop", "samples", "segments"} {
		if _, ok := m[k]; !ok {
			t.Errorf("brak pola %q", k)
		}
	}
	s := m["samples"].(map[string]any)
	for _, k := range []string{"t", "lat", "lon", "v", "heading", "accuracy", "alt"} {
		if _, ok := s[k]; !ok {
			t.Errorf("brak kolumny %q", k)
		}
	}
}

func TestDriveClasses(t *testing.T) {
	cases := []struct {
		k    string
		l    int
		want string
	}{
		{"motorway", 140, ClassMotorway}, {"trunk", 120, ClassExpressway}, {"trunk", 70, ClassNational},
		{"primary", 50, ClassCity}, {"primary", 90, ClassNational}, {"residential", 0, ClassResidential},
		{"tertiary", 0, ClassLocal}, {"service_other", 20, ClassResidential},
	}
	for _, c := range cases {
		if got := DriveClass(c.k, c.l); got != c.want {
			t.Errorf("%s/%d → %s, chciałem %s", c.k, c.l, got, c.want)
		}
	}
}

func TestProfileSliders(t *testing.T) {
	p, err := ProfileByName("calm", map[string]Range{ClassMotorway: {300, 320}})
	if err != nil {
		t.Fatal(err)
	}
	if p.CarVmax < 320 || Profiles["calm"].Classes[ClassMotorway].To != 135 {
		t.Error("suwak nie podniósł vmax auta albo zmienił profil bazowy")
	}
	if _, err := ProfileByName("calm", map[string]Range{"kosmos": {1, 2}}); err == nil {
		t.Error("nieznana klasa przeszła")
	}
}

func TestTrafficLevel(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", s, warsaw)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	// 14.12.2026 to poniedziałek
	if l := TrafficLevel(at("2026-12-14 07:40"), ClassCity); l < 0.75 {
		t.Errorf("poranny szczyt w mieście za luźny: %.2f", l)
	}
	if l := TrafficLevel(at("2026-12-14 03:00"), ClassCity); l > 0.15 {
		t.Errorf("w nocy za tłoczno: %.2f", l)
	}
	if a, b := TrafficLevel(at("2026-12-18 16:30"), ClassExpressway), TrafficLevel(at("2026-12-15 16:30"), ClassExpressway); a <= b {
		t.Errorf("piątek po południu na ekspresówce nie gorszy niż wtorek: %.2f vs %.2f", a, b)
	}
}

func TestTrafficSlowsAndOvertakes(t *testing.T) {
	p := profile(t, "normal")
	rt := straight(30000, "primary", 90)
	night, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-15 03:00", warsaw)
	peak, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-18 16:30", warsaw)
	a, err := Simulate(rt, Options{Profile: p, Seed: 3, Departure: night})
	if err != nil {
		t.Fatal(err)
	}
	b, err := Simulate(rt, Options{Profile: p, Seed: 3, Departure: peak})
	if err != nil {
		t.Fatal(err)
	}
	checkPhysics(t, a, p)
	checkPhysics(t, b, p)
	if b.Summary.DurationS <= a.Summary.DurationS {
		t.Errorf("w szczycie nie wolniej: %v s vs nocą %v s", b.Summary.DurationS, a.Summary.DurationS)
	}
	// w piątkowym szczycie tłok za duży na wyprzedzanie, ale we wtorek przed południem - tak
	mid, _ := time.ParseInLocation("2006-01-02 15:04", "2026-12-15 11:00", warsaw)
	d, _ := Simulate(rt, Options{Profile: p, Seed: 3, Departure: mid})
	checkPhysics(t, d, p)
	if d.Summary.Overtakes == 0 {
		t.Error("na 30 km krajówki we wtorek ani razu nie wyprzedził")
	}
	t.Logf("noc %v s, wtorek %v s (wyprzedzeń %d, tłok %.2f), piątek %v s (tłok %.2f)", a.Summary.DurationS, d.Summary.DurationS, d.Summary.Overtakes, d.Summary.Traffic, b.Summary.DurationS, b.Summary.Traffic)
	// prawdziwy ruch (TomTom): połowa prędkości → dużo wolniej niż nocą
	c, _ := Simulate(rt, Options{Profile: p, Seed: 3, Departure: night, Live: []LiveFlow{{Index: len(rt.Points) / 2, Factor: 0.5}}})
	if c.Summary.DurationS < a.Summary.DurationS*1.1 {
		t.Errorf("korek z TomTom nie spowolnił: %v vs %v", c.Summary.DurationS, a.Summary.DurationS)
	}
}

func TestPlannedStop(t *testing.T) {
	p := profile(t, "normal")
	rt := straight(6000, "primary", 90)
	a, _ := Simulate(rt, Options{Profile: p, Seed: 2, NoTraffic: true})
	mid := rt.Points[len(rt.Points)/2]
	b, err := Simulate(rt, Options{Profile: p, Seed: 2, NoTraffic: true, Stops: []Stop{{Lat: mid.Lat, Lon: mid.Lon, DurationS: 600}}})
	if err != nil {
		t.Fatal(err)
	}
	checkPhysics(t, b, p)
	if d := b.Summary.DurationS - a.Summary.DurationS; d < 600 || d > 660 {
		t.Errorf("postój 10 min wydłużył jazdę o %v s", d)
	}
	// telefon stoi w miejscu postoju (±20 m) przez ~10 min
	still := 0
	for i := range b.Ride.Samples.T {
		if b.Ride.Samples.V[i] == 0 && Distance(Point{Lat: b.Ride.Samples.Lat[i], Lon: b.Ride.Samples.Lon[i]}, mid) < 20 {
			still++
		}
	}
	if still < 590 {
		md, zeros := 1e9, 0
		for i := range b.Ride.Samples.T {
			if b.Ride.Samples.V[i] == 0 {
				zeros++
				md = math.Min(md, Distance(Point{Lat: b.Ride.Samples.Lat[i], Lon: b.Ride.Samples.Lon[i]}, mid))
			}
		}
		t.Errorf("w miejscu postoju stał tylko %d s (zer %d, najbliżej %.0f m)", still, zeros, md)
	}
}

// światła z mapy: zielone wyłącza czerwone (nawet przy RedChance = 1), czerwone stoi tyle, ile ustawione
func TestSignalRules(t *testing.T) {
	p := profile(t, "normal")
	p.RedChance = 1
	p.RedStop = Range{30, 30}
	rt := straight(2000, "secondary", 50)
	half := len(rt.Points) / 2
	rt.Edges = []Edge{
		{From: 0, To: half, Class: "secondary", Limit: 50, Signal: true},
		{From: half, To: len(rt.Points) - 1, Class: "secondary", Limit: 50},
	}
	sig := rt.Points[half]
	longest := func(r Result) int {
		still, best := 0, 0
		for i, v := range r.Ride.Samples.V {
			if v < 0.1 && i > 0 && i < len(r.Ride.Samples.V)-5 {
				still++
				best = max(best, still)
			} else {
				still = 0
			}
		}
		return best
	}
	green, err := Simulate(rt, Options{Profile: p, Seed: 3, NoTraffic: true, Signals: []SignalRule{{Lat: sig.Lat, Lon: sig.Lon}}})
	if err != nil {
		t.Fatal(err)
	}
	if l := longest(green); l > 2 {
		t.Errorf("zielone, a stał %d s", l)
	}
	red, err := Simulate(rt, Options{Profile: p, Seed: 3, NoTraffic: true, Signals: []SignalRule{{Lat: sig.Lat, Lon: sig.Lon, StopS: 90}}})
	if err != nil {
		t.Fatal(err)
	}
	if l := longest(red); l < 88 {
		t.Errorf("czerwone 90 s, a stał %d s", l)
	}
}
