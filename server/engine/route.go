// package engine - symulacja jazdy samochodem po trasie: prędkości zależne od drogi i profilu,
// przyspieszanie i hamowanie, zwalnianie na zakrętach, postoje na światłach i skrzyżowaniach,
// szum GPS. wynik to gotowy przebieg (próbki co 1 s), który telefon tylko odtwarza.
package engine

// point na trasie (stopnie, wysokość w metrach).
type Point struct {
	Lat, Lon, Alt float64
}

// edge - kawałek trasy o stałych cechach drogi, od punktu From do To (indeksy w Route.Points).
type Edge struct {
	From, To int
	// limit prędkości w km/h, 0 = nieznany.
	Limit int
	// klasa drogi tak jak podaje router: motorway, trunk, primary, secondary, tertiary, unclassified,
	// residential, service...
	Class string
	Name  string
	// sygnalizacja świetlna na końcu krawędzi.
	Signal bool
	// na końcu krawędzi wpada inna prawdziwa droga (nie wjazd na posesję).
	Junction bool
}

// maneuver - miejsce skrętu albo ronda (indeks w Route.Points).
type Maneuver struct {
	Index      int
	Turn       bool
	Roundabout bool
}

// route z routera sprowadzona do wspólnej postaci (Valhalla, GraphHopper).
type Route struct {
	Points    []Point
	Edges     []Edge
	Maneuvers []Maneuver
	Source    string
}

// klasy jazdy - to, czym steruje profil (suwaki w apce i panelu).
const (
	ClassMotorway    = "motorway"
	ClassExpressway  = "expressway"
	ClassNational    = "national"
	ClassLocal       = "local"
	ClassCity        = "city"
	ClassResidential = "residential"
)

var DriveClasses = []string{ClassCity, ClassResidential, ClassLocal, ClassNational, ClassExpressway, ClassMotorway}

// DriveClass - sprowadza klasę drogi z routera i limit do jednej z klas jazdy.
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
