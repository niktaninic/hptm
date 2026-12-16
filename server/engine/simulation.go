package engine

import (
	"errors"
	"math"
	"math/rand/v2"
	"strconv"
	"time"
)

// ride - the same thing the app reads in the :ride module (Ride.kt). sample columns every 1 s.
type Ride struct {
	Version  int       `json:"version"`
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Loop     bool      `json:"loop"`
	Samples  Samples   `json:"samples"`
	Segments []Segment `json:"segments"`
}

type Samples struct {
	T        []float64 `json:"t"`
	Lat      []float64 `json:"lat"`
	Lon      []float64 `json:"lon"`
	V        []float64 `json:"v"`
	Heading  []float64 `json:"heading"`
	Accuracy []float64 `json:"accuracy"`
	Alt      []float64 `json:"alt"`
}

type Segment struct {
	From  float64 `json:"from"`
	Road  string  `json:"road"`
	Limit *int    `json:"limit,omitempty"`
	Class string  `json:"class"`
}

// ride summary - for the lists in the panel and the app.
type Summary struct {
	LengthM   float64 `json:"length_m"`
	DurationS float64 `json:"duration_s"`
	VmaxKmh   float64 `json:"vmax_kmh"`
	AvgKmh    float64 `json:"avg_kmh"`
	Stops     int     `json:"stops"`
	Source    string  `json:"source"`
	// traffic - average traffic on the route (0 empty ... 1 jam) and how many times it overtook.
	Traffic   float64 `json:"traffic"`
	Overtakes int     `json:"overtakes"`
}

type Options struct {
	ID, Name string
	Profile  Profile
	Seed     uint64
	Loop     bool
	// GPS noise (metres, deviation). 0 = default 1.5 m, <0 = no noise (tests).
	GPSNoise float64
	// departure - when it starts (rush hours). zero = normal daytime traffic.
	Departure time.Time
	// live - real traffic at places on the route (TomTom), beats the model.
	Live []LiveFlow
	// NoTraffic - no other cars (physics tests).
	NoTraffic bool
	// stops - planned stops (station, break) at points the route goes through - in order.
	Stops []Stop
	// signals - lights set by hand on the map: StopS > 0 = always red for that many seconds, 0 = always green.
	Signals []SignalRule
	// GreenWave - after a green, the next lights within ~2 km are almost always green too.
	GreenWave bool
}

// SignalRule - lights set by hand at a point (matched to the route within ~40 m).
type SignalRule struct {
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	StopS float64 `json:"stop_s"`
}

// stop - a stop at a route point.
type Stop struct {
	Lat, Lon  float64
	DurationS float64
}

type Result struct {
	Ride    Ride    `json:"ride"`
	Summary Summary `json:"summary"`
	// simplified route line [[lat, lon], ...] for the map preview.
	Line [][2]float64 `json:"line"`
}

const step = 5.0 // m - route sampling density when computing speeds

// route sample every ~5 m
type pt struct {
	s, lat, lon, alt float64
	edge             int
}

type event struct {
	stop float64 // seconds standing (0 = no stop)
	vmax float64 // m/s - limit at this place (inf = none)
}

// simulate - computes the whole ride. deterministic for the same seed.
func Simulate(rt Route, o Options) (Result, error) {
	if len(rt.Points) < 2 || len(rt.Edges) == 0 {
		return Result{}, errors.New("route too short")
	}
	p := o.Profile
	if len(p.Classes) == 0 {
		return Result{}, errors.New("profile without classes")
	}
	rng := rand.New(rand.NewPCG(o.Seed, o.Seed^0x9e3779b97f4a7c15))
	uniform := func(r Range) float64 { return r.From + (r.To-r.From)*rng.Float64() }

	// --- 1. route every 5 m, an edge for every line segment
	segEdge := make([]int, len(rt.Points)) // edge index for segment point[j]→point[j+1]
	for i := range segEdge {
		segEdge[i] = -1
	}
	for k, e := range rt.Edges {
		for j := max(e.From, 0); j < e.To && j < len(segEdge); j++ {
			segEdge[j] = k
		}
	}
	for j := range segEdge { // gaps - take the previous edge
		if segEdge[j] < 0 {
			if j > 0 {
				segEdge[j] = segEdge[j-1]
			} else {
				segEdge[j] = 0
			}
		}
	}
	pointS := make([]float64, len(rt.Points))
	for j := 1; j < len(rt.Points); j++ {
		pointS[j] = pointS[j-1] + Distance(rt.Points[j-1], rt.Points[j])
	}
	length := pointS[len(pointS)-1]
	if length < 20 {
		return Result{}, errors.New("route shorter than 20 m")
	}
	n := int(math.Ceil(length/step)) + 1
	pts := make([]pt, n)
	j := 0
	for i := range n {
		s := math.Min(float64(i)*step, length)
		for j < len(rt.Points)-2 && pointS[j+1] < s {
			j++
		}
		seg := pointS[j+1] - pointS[j]
		f := 0.0
		if seg > 0 {
			f = (s - pointS[j]) / seg
		}
		a, b := rt.Points[j], rt.Points[j+1]
		pts[i] = pt{s: s, lat: lerp(a.Lat, b.Lat, f), lon: lerp(a.Lon, b.Lon, f), alt: lerp(a.Alt, b.Alt, f), edge: segEdge[j]}
	}
	idxAt := func(s float64) int { return min(n-1, max(0, int(math.Round(s/step)))) }

	// --- 2. target speed: stretches with the same class and limit, a random base from the range + wobble
	class := make([]string, len(rt.Edges))
	for k, e := range rt.Edges {
		class[k] = DriveClass(e.Class, e.Limit)
	}
	vmax := make([]float64, n)
	{
		var base float64
		prevKey := ""
		ou := 0.0
		for i := range n {
			e := rt.Edges[pts[i].edge]
			cl := class[pts[i].edge]
			key := cl + "|" + strconv.Itoa(e.Limit)
			if key != prevKey {
				r, ok := p.Classes[cl]
				if !ok {
					r = Range{50, 50}
				}
				base = uniform(r)
				if p.Limits && e.Limit > 0 {
					base = math.Min(base, float64(e.Limit)*p.Tolerance)
				}
				prevKey = key
			}
			// wobble: an Ornstein-Uhlenbeck process along the road (faster changes in town)
			L := 400.0
			if cl == ClassCity || cl == ClassResidential {
				L = 120
			}
			ou += -ou*step/L + math.Sqrt(2*step/L)*rng.NormFloat64()
			v := base * (1 + p.Variation*math.Max(-2.5, math.Min(2.5, ou)))
			// wobble doesn't go above the top of the range (maniac: motorway 200-250, not 267)
			if r, ok := p.Classes[cl]; ok && v > r.To {
				v = r.To - (v-r.To)*0.3
			}
			vmax[i] = v / 3.6
		}
	}

	// --- 2b. traffic: busyness by the hour (or real from TomTom), slower cars ahead and overtaking
	level := make([]float64, n)
	overtakes := 0
	trafficSum := 0.0
	if !o.NoTraffic {
		// roughly when it'll be at a given place (from target speeds) - for rush hours
		live := make([]float64, n) // 0 = no data
		for _, lf := range o.Live {
			if lf.Index < 0 || lf.Index >= len(pointS) || lf.Factor <= 0 {
				continue
			}
			c := idxAt(pointS[lf.Index])
			// a sample covers ±2.5 km (we ask TomTom every ~5 km)
			for i := max(0, c-500); i < min(n, c+500); i++ {
				live[i] = math.Max(0.1, math.Min(1, lf.Factor))
			}
		}
		tEst := 0.0
		for i := range n {
			if i > 0 {
				tEst += step / math.Max(3, vmax[i])
			}
			cl := class[pts[i].edge]
			lv := 0.3
			if !o.Departure.IsZero() {
				lv = TrafficLevel(o.Departure.Add(time.Duration(tEst*float64(time.Second))), cl)
			}
			f := trafficSpeed(lv, cl)
			if live[i] > 0 {
				f = live[i]
				lv = math.Max(lv, math.Min(1, 0.35+(1-live[i])*1.2))
			}
			level[i] = lv
			trafficSum += lv
			vmax[i] *= f
		}

		// slower cars outside town: catches up, follows, then overtakes (or the other one turns off)
		next := rng.ExpFloat64() * 1000 / math.Max(0.05, encounterRate(level[0], class[pts[0].edge]))
		for i := 0; i < n; {
			cl := class[pts[i].edge]
			if pts[i].s < next {
				i++
				continue
			}
			rate := encounterRate(level[i], cl)
			next = pts[i].s + rng.ExpFloat64()*1000/math.Max(0.05, rate)
			if rate == 0 || vmax[i] < 45/3.6 {
				i++
				continue
			}
			slow := vmax[i] * (0.68 + 0.2*rng.Float64()) // a truck, someone calmer
			followM := uniform(p.Follow) * (1 + level[i])
			if cl == ClassMotorway || cl == ClassExpressway {
				followM *= 0.35 // two lanes - moves to the left one quickly
			}
			end := min(n-1, i+int(followM/step))
			for j := i; j <= end; j++ {
				vmax[j] = math.Min(vmax[j], slow)
			}
			i = end + 1
			if level[min(n-1, i)] > 0.75 || i >= n-1 {
				continue // in traffic there's nowhere to go - the other one just turns off
			}
			// overtaking: faster than usual for a bit (but not above the car and not in a bend - that's below)
			overtakes++
			oEnd := min(n-1, i+int(uniform(p.Overtake)/step))
			boost := 1 + p.OvertakeBoost*(0.7+0.6*rng.Float64())
			for j := i; j <= oEnd; j++ {
				vmax[j] = math.Min(vmax[j]*boost, math.Max(p.CarVmax, 60)/3.6*0.95)
			}
			i = oEnd + 1
		}
	}

	// --- 3. bends: radius from the heading change over ±40 m (sharp ones over ±15 m)
	heading := make([]float64, n)
	for i := range n - 1 {
		heading[i] = Heading(point(pts[i]), point(pts[i+1]))
	}
	heading[n-1] = heading[max(0, n-2)]
	for i := range n {
		R := math.Inf(1)
		for _, w := range []int{8, 3} {
			a, b := max(0, i-w), min(n-1, i+w)
			dth := math.Abs(rad(angleDiff(heading[a], heading[max(a, b-1)])))
			ds := pts[b].s - pts[a].s
			if w == 3 && dth < rad(35) {
				continue // on the short window only really sharp bends (skips "teeth" from the map)
			}
			if dth > 1e-3 && ds > 0 {
				R = math.Min(R, ds/dth)
			}
		}
		vmax[i] = math.Min(vmax[i], math.Sqrt(p.Lateral*R))
	}

	// --- 4. events: turns, roundabouts, lights, junctions in town
	events := map[int]*event{}
	addEvent := func(i int, stop, v float64) {
		ev := events[i]
		if ev == nil {
			// neighbouring events (±30 m) merge into one
			for d := -6; d <= 6; d++ {
				if e2 := events[i+d]; e2 != nil {
					ev = e2
					break
				}
			}
		}
		if ev == nil {
			ev = &event{vmax: math.Inf(1)}
			events[i] = ev
		}
		ev.stop = math.Max(ev.stop, stop)
		ev.vmax = math.Min(ev.vmax, v)
	}
	urban := func(i int) bool {
		k := class[pts[i].edge]
		return k == ClassCity || k == ClassResidential
	}
	for _, m := range rt.Maneuvers {
		if m.Index <= 0 || m.Index >= len(rt.Points)-1 {
			continue
		}
		i := idxAt(pointS[m.Index])
		v := math.Inf(1)
		if m.Roundabout {
			v = uniform(p.Roundabout) / 3.6
		} else if m.Turn {
			v = uniform(p.Turn) / 3.6
		}
		stop := 0.0
		if (m.Turn || m.Roundabout) && urban(i) && rng.Float64() < p.YieldChance {
			stop = uniform(p.YieldStop)
		}
		addEvent(i, stop, v)
	}
	// lights by hand: nearest route sample (up to ~40 m); red becomes a stop right away, green turns off randomness nearby
	ruled := map[int]bool{}
	for _, r := range o.Signals {
		best, bestD := -1, 40.0
		for i := range pts {
			if d := Distance(Point{Lat: pts[i].lat, Lon: pts[i].lon}, Point{Lat: r.Lat, Lon: r.Lon}); d < bestD {
				best, bestD = i, d
			}
		}
		if best < 0 {
			continue
		}
		for d := -8; d <= 8; d++ {
			ruled[best+d] = true
		}
		if r.StopS > 0 {
			addEvent(best, math.Min(r.StopS, 600), 0)
		}
	}
	lastGreenS := math.Inf(-1)
	for _, e := range rt.Edges {
		if e.To <= 0 || e.To >= len(rt.Points)-1 {
			continue
		}
		i := idxAt(pointS[e.To])
		switch {
		case e.Signal:
			if ruled[i] {
				continue // set by hand
			}
			chance := p.RedChance
			if o.GreenWave && pts[i].s-lastGreenS < 2000 {
				chance *= 0.12 // green wave: rarely hits a red
			}
			if rng.Float64() < chance {
				addEvent(i, uniform(p.RedStop), 0)
			} else {
				lastGreenS = pts[i].s
			}
		case e.Junction && urban(i):
			r := rng.Float64()
			if r < p.YieldChance*0.25 {
				addEvent(i, uniform(p.YieldStop)*0.6, 0)
			} else if r < p.YieldChance*0.25+0.15 {
				addEvent(i, 0, (12+rng.Float64()*15)/3.6) // someone pulls out, we slow down
			}
		}
	}
	// town jam: "stop and go" - stands for a few seconds every bit
	if !o.NoTraffic {
		for i := 20; i < n-20; i += 20 { // every 100 m
			if urban(i) && level[i] > 0.7 && rng.Float64() < (level[i]-0.7)*1.2 {
				addEvent(i, 2+rng.Float64()*10, 0)
			}
		}
	}
	// planned stops: in order along the route, the first pass closer than 30 m (on a round trip
	// the route goes there twice - stop only the first time), otherwise the nearest place further on
	from := 1
	for _, st := range o.Stops {
		if st.DurationS <= 0 {
			continue
		}
		sp := Point{Lat: st.Lat, Lon: st.Lon}
		best, bestD := -1, math.Inf(1)
		for i := from; i < n-1; i++ {
			d := Distance(point(pts[i]), sp)
			if d < bestD {
				best, bestD = i, d
			} else if bestD < 30 {
				break // already at the point and moving away - that's the pass
			}
		}
		if best < 0 || bestD > 500 {
			continue // point far from the route - the router skipped it
		}
		ev := events[best]
		if ev == nil {
			ev = &event{vmax: 0}
			events[best] = ev
		}
		ev.stop += st.DurationS
		ev.vmax = 0
		from = best + 1
	}
	for i, ev := range events {
		if ev.stop > 0 {
			ev.vmax = 0
		}
		vmax[i] = math.Min(vmax[i], ev.vmax)
	}
	vmax[0], vmax[n-1] = 0, 0

	// --- 5. speeds with limited acceleration (forward) and braking (backward)
	carV := math.Max(p.CarVmax, 60) / 3.6
	v := make([]float64, n)
	for i := 1; i < n; i++ {
		ds := pts[i].s - pts[i-1].s
		a := p.Accel * math.Max(0.12, 1-math.Pow(v[i-1]/carV, 2))
		v[i] = math.Min(vmax[i], math.Sqrt(v[i-1]*v[i-1]+2*a*ds))
	}
	for i := n - 2; i >= 0; i-- {
		ds := pts[i+1].s - pts[i].s
		v[i] = math.Min(v[i], math.Sqrt(v[i+1]*v[i+1]+2*p.Brake*ds))
	}

	// --- 6. time: nodes (t, s, v), stops as two nodes at the same place
	type knot struct{ t, s, v float64 }
	knots := make([]knot, 0, n+len(events))
	t := 0.0
	stops := 0
	for i := range n {
		if i > 0 {
			ds := pts[i].s - pts[i-1].s
			avg := (v[i] + v[i-1]) / 2
			if avg < 0.3 {
				avg = 0.3
			}
			t += ds / avg
		}
		knots = append(knots, knot{t, pts[i].s, v[i]})
		if ev := events[i]; ev != nil && ev.stop > 0 && i > 0 && i < n-1 {
			t += ev.stop
			stops++
			knots = append(knots, knot{t, pts[i].s, 0})
		}
	}
	t += 3 // stands at the destination for a moment
	knots = append(knots, knot{t, length, 0})

	// --- 7. samples every 1 s
	T := int(math.Ceil(t))
	smp := Samples{}
	noise := o.GPSNoise
	if noise == 0 {
		noise = 1.5
	}
	var nE, nN, nD float64 // GPS noise (OU in time, τ ≈ 15 s)
	lastHeading := heading[0]
	ki := 0
	segs := []Segment{}
	prevSeg := ""
	vmaxReached := 0.0
	for k := 0; k <= T; k++ {
		tk := math.Min(float64(k), t)
		for ki < len(knots)-2 && knots[ki+1].t < tk {
			ki++
		}
		a, b := knots[ki], knots[ki+1]
		var s, vk float64
		if b.t-a.t > 1e-9 {
			tau := tk - a.t
			acc := (b.v - a.v) / (b.t - a.t)
			s = a.s + a.v*tau + acc*tau*tau/2
			vk = a.v + acc*tau
			s = math.Min(math.Max(s, a.s), b.s)
		} else {
			s, vk = b.s, b.v
		}
		vk = math.Max(0, vk)
		i := min(n-2, int(s/step))
		f := (s - pts[i].s) / math.Max(1e-9, pts[i+1].s-pts[i].s)
		f = math.Min(1, math.Max(0, f))
		pos := Point{lerp(pts[i].lat, pts[i+1].lat, f), lerp(pts[i].lon, pts[i+1].lon, f), lerp(pts[i].alt, pts[i+1].alt, f)}
		if vk > 0.5 {
			lastHeading = heading[i]
		}
		acc := 3.5
		if noise > 0 {
			c := 1.0 / 15
			nE += -nE*c + noise*math.Sqrt(2*c)*rng.NormFloat64()
			nN += -nN*c + noise*math.Sqrt(2*c)*rng.NormFloat64()
			nD += -nD*0.1 + 0.6*rng.NormFloat64()
			pos = offset(pos, nE, nN)
			acc = math.Min(12, math.Max(2.5, 3+0.8*math.Hypot(nE, nN)+nD))
		}
		smp.T = append(smp.T, float64(k))
		smp.Lat = append(smp.Lat, round(pos.Lat, 1e6))
		smp.Lon = append(smp.Lon, round(pos.Lon, 1e6))
		smp.V = append(smp.V, round(vk, 100))
		smp.Heading = append(smp.Heading, round(lastHeading, 10))
		smp.Accuracy = append(smp.Accuracy, round(acc, 10))
		smp.Alt = append(smp.Alt, round(pos.Alt, 10))
		vmaxReached = math.Max(vmaxReached, vk)

		e := rt.Edges[pts[i].edge]
		cl := class[pts[i].edge]
		key := e.Name + "|" + strconv.Itoa(e.Limit) + "|" + cl
		if key != prevSeg {
			sg := Segment{From: float64(k), Road: e.Name, Class: cl}
			if e.Limit > 0 {
				l := e.Limit
				sg.Limit = &l
			}
			segs = append(segs, sg)
			prevSeg = key
		}
	}

	return Result{
		Ride: Ride{Version: 1, ID: o.ID, Name: o.Name, Loop: o.Loop, Samples: smp, Segments: segs},
		Summary: Summary{
			LengthM: math.Round(length), DurationS: math.Round(t),
			VmaxKmh: round(vmaxReached*3.6, 10), AvgKmh: round(length/t*3.6, 10),
			Stops: stops, Source: rt.Source,
			Traffic: round(trafficSum/float64(n), 100), Overtakes: overtakes,
		},
		Line: Simplify(rt.Points, 8),
	}, nil
}

func point(p pt) Point { return Point{p.lat, p.lon, p.alt} }

func round(x, scale float64) float64 { return math.Round(x*scale) / scale }

// simplify - Douglas-Peucker with a tolerance in metres; returns [[lat, lon], ...].
func Simplify(p []Point, tol float64) [][2]float64 {
	if len(p) == 0 {
		return nil
	}
	keep := make([]bool, len(p))
	keep[0], keep[len(p)-1] = true, true
	type span struct{ a, b int }
	stack := []span{{0, len(p) - 1}}
	for len(stack) > 0 {
		q := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if q.b-q.a < 2 {
			continue
		}
		maxD, maxI := 0.0, -1
		for i := q.a + 1; i < q.b; i++ {
			if d := distToSegment(p[i], p[q.a], p[q.b]); d > maxD {
				maxD, maxI = d, i
			}
		}
		if maxD > tol {
			keep[maxI] = true
			stack = append(stack, span{q.a, maxI}, span{maxI, q.b})
		}
	}
	var out [][2]float64
	for i, k := range keep {
		if k {
			out = append(out, [2]float64{round(p[i].Lat, 1e5), round(p[i].Lon, 1e5)})
		}
	}
	return out
}

// distToSegment - metres from p to segment ab (projection on a local plane).
func distToSegment(p, a, b Point) float64 {
	kx := math.Cos(rad(a.Lat)) * earthRadius * math.Pi / 180
	ky := earthRadius * math.Pi / 180
	bx, by := (b.Lon-a.Lon)*kx, (b.Lat-a.Lat)*ky
	px, py := (p.Lon-a.Lon)*kx, (p.Lat-a.Lat)*ky
	l2 := bx*bx + by*by
	f := 0.0
	if l2 > 0 {
		f = math.Max(0, math.Min(1, (px*bx+py*by)/l2))
	}
	return math.Hypot(px-f*bx, py-f*by)
}
