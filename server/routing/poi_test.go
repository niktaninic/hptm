package routing

import "testing"

func TestPOIAlong(t *testing.T) {
	// a line heading east along 54.0° (≈ 6.5 km)
	line := [][2]float64{{54, 18.0}, {54, 18.05}, {54, 18.1}}
	el := func(lat, lon float64, tags map[string]string) element { return element{Lat: lat, Lon: lon, Tags: tags} }
	got := poiAlong(line, []element{
		el(54.0001, 18.06, map[string]string{"highway": "traffic_signals"}),
		el(54.0001, 18.0602, map[string]string{"highway": "traffic_signals"}), // the same junction node (~13 m)
		el(54, 18.02, map[string]string{"railway": "level_crossing"}),
		el(54, 18.09, map[string]string{"highway": "speed_camera", "maxspeed": "70"}),
		el(54.01, 18.03, map[string]string{"highway": "stop"}), // ~1 km from the route
		el(54, 18.04, map[string]string{"highway": "bus_stop"}),
	})
	kinds := ""
	for _, p := range got {
		kinds += p.Kind + " "
	}
	if kinds != "rail signal camera " {
		t.Fatalf("kinds: %q", kinds)
	}
	if got[2].MaxSpeed != "70" || got[0].Km < 1.2 || got[0].Km > 1.4 {
		t.Errorf("bad point: %+v", got)
	}
}
