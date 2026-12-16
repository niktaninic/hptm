package engine

import (
	"math"
	"time"
)

// ruch na drogach: jak bardzo jest tłoczno o danej porze (model godzin szczytu) i ewentualnie
// prawdziwe prędkości z serwisu ruchu (TomTom) dla miejsc na trasie.

var warsaw = func() *time.Location {
	l, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return time.FixedZone("CET", 3600)
	}
	return l
}()

// LiveFlow - prawdziwy ruch w punkcie trasy: index w Route.Points, Factor = obecna / swobodna prędkość.
type LiveFlow struct {
	Index  int     `json:"index"`
	Factor float64 `json:"factor"`
}

// bump - dzwon wokół godziny c o szerokości w (godziny), 0...1.
func bump(h, c, w float64) float64 {
	d := (h - c) / w
	return math.Exp(-d * d / 2)
}

// TrafficLevel - tłok na drodze danej klasy o danej chwili: 0 = pusto (noc), ~0.3 = zwyczajnie, 1 = korek.
func TrafficLevel(t time.Time, class string) float64 {
	t = t.In(warsaw)
	h := float64(t.Hour()) + float64(t.Minute())/60
	wd := t.Weekday()
	urban := class == ClassCity || class == ClassResidential

	// tło: w dzień zwyczajny ruch, w nocy pusto
	day := 0.08 + 0.27*smooth(h, 5, 7) - 0.27*smooth(h, 21, 23.5)
	var peak float64
	switch wd {
	case time.Saturday:
		peak = 0.25 * bump(h, 12.5, 2.2) // zakupy
		if !urban {
			peak = 0.15 * bump(h, 11, 2.5)
		}
	case time.Sunday:
		day *= 0.7
		if !urban {
			peak = 0.3 * bump(h, 17.5, 2) // powroty z weekendu
		}
	default:
		// nie znamy wielkości miasta - szczyt jak w średnim mieście; poza miastem tylko gęściej, nie korek
		morning, afternoon := 0.45, 0.5
		if !urban {
			morning, afternoon = 0.12, 0.17
		}
		if wd == time.Friday {
			afternoon += 0.08
			if !urban {
				afternoon += 0.08 // wyjazdy na weekend
			}
		}
		peak = morning*bump(h, 7.6, 0.8) + afternoon*bump(h, 16.2, 1.2)
	}
	if class == ClassResidential {
		peak *= 0.5
	}
	return math.Max(0, math.Min(1, day+peak))
}

// smooth - płynne przejście 0→1 między godzinami a i b.
func smooth(h, a, b float64) float64 {
	x := math.Max(0, math.Min(1, (h-a)/(b-a)))
	return x * x * (3 - 2*x)
}

// trafficSpeed - o ile wolniej jedzie się w tłoku (mnożnik prędkości docelowej).
func trafficSpeed(level float64, class string) float64 {
	drop := map[string]float64{
		ClassCity: 0.6, ClassResidential: 0.3, ClassLocal: 0.25,
		ClassNational: 0.35, ClassExpressway: 0.45, ClassMotorway: 0.4,
	}[class]
	// do ~0.35 prawie bez wpływu (jedzie się „swoje”), potem coraz wolniej
	x := math.Max(0, (level-0.35)/0.65)
	return 1 - drop*x*x
}

// encounterRate - ile razy na kilometr dojeżdża się do wolniejszego auta (bez tłoku → mało).
func encounterRate(level float64, class string) float64 {
	base := map[string]float64{
		ClassLocal: 0.25, ClassNational: 0.5, ClassExpressway: 0.35, ClassMotorway: 0.3,
	}[class]
	return base * (0.25 + 1.5*level)
}
