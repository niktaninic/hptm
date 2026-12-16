// package engine - simulating a car driving along a route: speeds depending on the road and profile,
// acceleration and braking, slowing for bends, stops at lights and junctions,
// GPS noise. the result is a ready ride (samples every 1 s) that the phone just plays back.
package engine

// point on the route (degrees, altitude in metres).
type Point struct {
	Lat, Lon, Alt float64
}

// edge - a piece of the route with constant road features, from point From to To (indexes in Route.Points).
type Edge struct {
	From, To int
	// speed limit in km/h, 0 = unknown.
	Limit int
	// road class as the router reports it: motorway, trunk, primary, secondary, tertiary, unclassified,
	// residential, service...
	Class string
	Name  string
	// traffic lights at the end of the edge.
	Signal bool
	// another real road joins at the end of the edge (not a driveway).
	Junction bool
}

// maneuver - a turn or roundabout (index in Route.Points).
type Maneuver struct {
	Index      int
	Turn       bool
	Roundabout bool
}

// route from a router brought to a common shape (Valhalla, GraphHopper).
type Route struct {
	Points    []Point
	Edges     []Edge
	Maneuvers []Maneuver
	Source    string
}

// drive classes - what a profile controls (sliders in the app and the panel).
const (
	ClassMotorway    = "motorway"
	ClassExpressway  = "expressway"
	ClassNational    = "national"
	ClassLocal       = "local"
	ClassCity        = "city"
	ClassResidential = "residential"
)

var DriveClasses = []string{ClassCity, ClassResidential, ClassLocal, ClassNational, ClassExpressway, ClassMotorway}

// DriveClass - maps the router's road class and limit to one of the drive classes.
func DriveClass(roadClass string, limit int) string {
	switch roadClass {
	case "motorway", "motorway_link":
		return ClassMotorway
	case "service", "service_other", "living_street", "residential", "track", "road":
		return ClassResidential
	}
	if roadClass == "trunk" && (limit == 0 || limit >= 110) {
		return ClassExpressway
	}
	if limit > 0 && limit <= 60 {
		return ClassCity
	}
	switch roadClass {
	case "trunk", "trunk_link", "primary", "primary_link", "secondary", "secondary_link":
		return ClassNational
	}
	return ClassLocal
}
