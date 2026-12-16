package engine

import "fmt"

// range of values (km/h or seconds).
type Range struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// driving profile - how the driver drives. values in km/h, m/s², seconds.
type Profile struct {
	Name string `json:"name"`
	// target speed per drive class (km/h); drawn from the range for every stretch.
	Classes map[string]Range `json:"classes"`
	// whether to follow signs: target = min(range, limit × Tolerance).
	Limits    bool    `json:"limits"`
	Tolerance float64 `json:"tolerance"`
	// acceleration (at low speed) and braking, m/s².
	Accel float64 `json:"accel"`
	Brake float64 `json:"brake"`
	// lateral acceleration in bends, m/s² - the more, the faster it takes curves.
	Lateral float64 `json:"lateral"`
	// top speed of the car (km/h) - near it acceleration drops to the minimum.
	CarVmax float64 `json:"car_vmax"`
	// lights: chance of a red and how long it stands.
	RedChance float64 `json:"red_chance"`
	RedStop   Range   `json:"red_stop"`
	// turns and junctions in town: chance of having to stop (give way), and for how long.
	YieldChance float64 `json:"yield_chance"`
	YieldStop   Range   `json:"yield_stop"`
	// speed in a turn and on a roundabout (km/h).
	Turn       Range `json:"turn"`
	Roundabout Range `json:"roundabout"`
	// speed wobble around the target (0.07 = ±7%).
	Variation float64 `json:"variation"`
	// behind a slower car: how many metres it follows before overtaking.
	Follow Range `json:"follow"`
	// overtaking: how much faster than usual (0.15 = +15%) and over what distance (m).
	OvertakeBoost float64 `json:"overtake_boost"`
	Overtake      Range   `json:"overtake"`
}

const DefaultProfile = "normal"

// ready profiles to pick (calm, normal, maniac).
var Profiles = map[string]Profile{
	"calm": {
		Name: "calm",
		Classes: map[string]Range{
			ClassCity: {40, 50}, ClassResidential: {20, 30}, ClassLocal: {60, 80},
			ClassNational: {80, 90}, ClassExpressway: {105, 120}, ClassMotorway: {115, 135},
		},
		Limits: true, Tolerance: 1.0,
		Accel: 1.8, Brake: 2.5, Lateral: 2.0, CarVmax: 180,
		RedChance: 0.6, RedStop: Range{15, 60},
		YieldChance: 0.5, YieldStop: Range{2, 6},
		Turn: Range{15, 22}, Roundabout: Range{22, 30},
		Variation: 0.05,
		Follow:    Range{700, 3000}, OvertakeBoost: 0.08, Overtake: Range{350, 550},
	},
	"normal": {
		Name: "normal",
		Classes: map[string]Range{
			ClassCity: {45, 57}, ClassResidential: {25, 35}, ClassLocal: {70, 90},
			ClassNational: {85, 100}, ClassExpressway: {115, 135}, ClassMotorway: {135, 155},
		},
		Limits: true, Tolerance: 1.12,
		Accel: 2.5, Brake: 3.2, Lateral: 2.6, CarVmax: 210,
		RedChance: 0.5, RedStop: Range{10, 50},
		YieldChance: 0.35, YieldStop: Range{1, 5},
		Turn: Range{18, 28}, Roundabout: Range{25, 35},
		Variation: 0.07,
		Follow:    Range{300, 1500}, OvertakeBoost: 0.15, Overtake: Range{250, 450},
	},
	"crazy": {
		Name: "crazy",
		Classes: map[string]Range{
			ClassCity: {55, 75}, ClassResidential: {30, 45}, ClassLocal: {90, 120},
			ClassNational: {110, 140}, ClassExpressway: {170, 200}, ClassMotorway: {200, 250},
		},
		Limits: false, Tolerance: 1.0,
		Accel: 3.6, Brake: 5.0, Lateral: 3.6, CarVmax: 280,
		RedChance: 0.4, RedStop: Range{8, 40},
		YieldChance: 0.2, YieldStop: Range{1, 3},
		Turn: Range{22, 35}, Roundabout: Range{30, 42},
		Variation: 0.09,
		Follow:    Range{80, 500}, OvertakeBoost: 0.25, Overtake: Range{200, 350},
	},
}

// ProfileByName - a ready profile with drive class ranges optionally overridden (sliders).
func ProfileByName(name string, classes map[string]Range) (Profile, error) {
	if name == "" {
		name = DefaultProfile
	}
	base, ok := Profiles[name]
	if !ok {
		return Profile{}, fmt.Errorf("unknown profile %q", name)
	}
	p := base
	p.Classes = make(map[string]Range, len(base.Classes))
	for k, v := range base.Classes {
		p.Classes[k] = v
	}
	for k, v := range classes {
		if _, ok := base.Classes[k]; !ok {
			return Profile{}, fmt.Errorf("unknown road class %q", k)
		}
		if v.From <= 0 || v.To < v.From || v.To > 400 {
			return Profile{}, fmt.Errorf("bad range for %s: %v-%v km/h", k, v.From, v.To)
		}
		p.Classes[k] = v
		if v.To*1.15 > p.CarVmax {
			p.CarVmax = v.To * 1.15
		}
	}
	return p, nil
}
