package engine

import (
	"math"
	"time"
)

// traffic: how busy it is at a given time (rush hour model) and optionally
// real speeds from a traffic service (TomTom) for places on the route.

var warsaw = func() *time.Location {
	l, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return l
}()

// LiveFlow - real traffic at a route point: index in Route.Points, Factor = current / free-flow speed.
type LiveFlow struct {
	Index  int     `json:"index"`
	Factor float64 `json:"factor"`
}

// bump - a bell around hour c with width w (hours), 0...1.
func bump(h, c, w float64) float64 {
	d := (h - c) / w
	return math.Exp(-d * d / 2)
}

// TrafficLevel - how busy a road of a given class is at a given moment: 0 = empty (night), ~0.3 = normal, 1 = jam.
func TrafficLevel(t time.Time, class string) float64 {
	t = t.In(warsaw)
	h := float64(t.Hour()) + float64(t.Minute())/60
	wd := t.Weekday()
	urban := class == ClassCity || class == ClassResidential

	// background: normal traffic by day, empty at night
	day := 0.08 + 0.27*smooth(h, 5, 7) - 0.27*smooth(h, 21, 23.5)
	var peak float64
	switch wd {
	case time.Saturday:
		peak = 0.25 * bump(h, 12.5, 2.2) // shopping
		if !urban {
			peak = 0.15 * bump(h, 11, 2.5)
		}
	case time.Sunday:
		day *= 0.7
		if !urban {
			peak = 0.3 * bump(h, 17.5, 2) // coming back after the weekend
		}
	default:
		// we don't know the city size - rush hour like a mid-sized city; outside towns just denser, not jammed
		morning, afternoon := 0.45, 0.5
		if !urban {
			morning, afternoon = 0.12, 0.17
		}
		if wd == time.Friday {
			afternoon += 0.08
			if !urban {
				afternoon += 0.08 // leaving for the weekend
			}
		}
		peak = morning*bump(h, 7.6, 0.8) + afternoon*bump(h, 16.2, 1.2)
	}
	if class == ClassResidential {
		peak *= 0.5
	}
	return math.Max(0, math.Min(1, day+peak))
}

// smooth - a smooth 0→1 transition between hours a and b.
func smooth(h, a, b float64) float64 {
	x := math.Max(0, math.Min(1, (h-a)/(b-a)))
	return x * x * (3 - 2*x)
}

// trafficSpeed - how much slower you go in traffic (multiplier of the target speed).
func trafficSpeed(level float64, class string) float64 {
	drop := map[string]float64{
		ClassCity: 0.6, ClassResidential: 0.3, ClassLocal: 0.25,
		ClassNational: 0.35, ClassExpressway: 0.45, ClassMotorway: 0.4,
	}[class]
	// up to ~0.35 almost no effect (you drive "your own"), then slower and slower
	x := math.Max(0, (level-0.35)/0.65)
	return 1 - drop*x*x
}

// encounterRate - how many times per km you catch up with a slower car (no traffic → rarely).
func encounterRate(level float64, class string) float64 {
	base := map[string]float64{
		ClassLocal: 0.25, ClassNational: 0.5, ClassExpressway: 0.35, ClassMotorway: 0.3,
	}[class]
	return base * (0.25 + 1.5*level)
}
