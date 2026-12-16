package routing

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"hptm/server/engine"
	"hptm/server/stats"
)

// TomTom - prawdziwy ruch „na teraz” (traffic Flow, darmowo ~2500 zapytań dziennie). bez klucza nic nie robi.
type TomTom struct {
	URL string // https://api.tomtom.com
	Key string
}

// darmowe limity TomTom na dobę (Freemium): zwykłe zapytania i kafelki osobno. trochę zapasu zostawiamy.
const (
	DailyLimit      = 2500
	DailyTileLimit  = 50000
	limitReserve    = 100
	tileCacheTTL    = 2 * time.Minute
	tileCacheMaxLen = 3000
)

// used - ile dziś poszło do usługi (z liczników panelu deweloperskiego).
func used(service string) int64 {
	_, today := stats.Today()
	c := today[service]
	return c.Requests
}

const (
	liveEvery = 5000.0 // m - co ile pytamy o ruch na trasie
	liveMax   = 40     // najwięcej zapytań na jeden przejazd
	// prawdziwy ruch ma sens tylko dla jazdy zaraz - na później zostaje model godzin szczytu
	liveWindow = 45 * time.Minute
)

// pamięć ruchu w punktach: ta sama trasa liczona drugi raz w ciągu kilku minut nie zjada limitu TomTom
const flowCacheTTL = 3 * time.Minute

type flowHit struct {
	v  float64
	at time.Time
}

var (
	flowMu    sync.Mutex
	flowCache = map[string]flowHit{}
)

// flow - obecna / swobodna prędkość w punkcie (0...1). punkty zaokrąglone do ~100 m i pamiętane 3 min.
func (t *TomTom) flow(ctx context.Context, p engine.Point) (float64, error) {
	key := fmt.Sprintf("%.3f,%.3f", p.Lat, p.Lon)
	flowMu.Lock()
	if h, ok := flowCache[key]; ok && time.Since(h.at) < flowCacheTTL {
		flowMu.Unlock()
		stats.Cached("tomtom")
		return h.v, nil
	}
	flowMu.Unlock()
	v, err := t.flowNow(ctx, p)
	if err == nil {
		flowMu.Lock()
		if len(flowCache) > 5000 {
			clear(flowCache)
		}
		flowCache[key] = flowHit{v, time.Now()}
		flowMu.Unlock()
	}
	return v, err
}

func (t *TomTom) flowNow(ctx context.Context, p engine.Point) (float64, error) {
	var r struct {
		Flow struct {
			Current    float64 `json:"currentSpeed"`
			FreeFlow   float64 `json:"freeFlowSpeed"`
			Confidence float64 `json:"confidence"`
			Closed     bool    `json:"roadClosure"`
		} `json:"flowSegmentData"`
	}
	u := fmt.Sprintf("%s/traffic/services/4/flowSegmentData/absolute/10/json?unit=KMPH&point=%.5f,%.5f&key=%s", t.URL, p.Lat, p.Lon, t.Key)
	if err := getJSON(ctx, u, &r); err != nil {
		return 0, err
	}
	f := r.Flow
	if f.Closed || f.FreeFlow <= 0 || f.Confidence < 0.5 {
		return 0, nil // nic pewnego - zostaje model
	}
	return min(1, f.Current/f.FreeFlow), nil
}

// LiveFlow - ruch w punktach trasy co ~5 km, jeśli jest klucz i jazda jest teraz. błędy nie przerywają liczenia.
func (r *Router) LiveFlow(ctx context.Context, rt engine.Route, departure time.Time) []engine.LiveFlow {
	t := r.TomTom
	if t == nil || t.Key == "" || len(rt.Points) < 2 {
		return nil
	}
	if d := time.Until(departure); d > liveWindow || d < -liveWindow {
		return nil
	}
	if used("tomtom")+liveMax > DailyLimit-limitReserve {
		log.Println("TomTom: dzienny limit prawie wyczerpany - ruch z modelu")
		return nil
	}
	// punkty co liveEvery metrów (przy bardzo długiej trasie rzadziej, żeby nie przekroczyć liveMax)
	length := 0.0
	for i := 1; i < len(rt.Points); i++ {
		length += engine.Distance(rt.Points[i-1], rt.Points[i])
	}
	every := max(liveEvery, length/liveMax)
	var idx []int
	s, nextS := 0.0, every/2
	for i := 1; i < len(rt.Points); i++ {
		s += engine.Distance(rt.Points[i-1], rt.Points[i])
		if s >= nextS {
			idx = append(idx, i)
			nextS += every
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out := make([]engine.LiveFlow, len(idx))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for k, i := range idx {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			f, err := t.flow(ctx, rt.Points[i])
			if err == nil && f > 0 {
				out[k] = engine.LiveFlow{Index: i, Factor: f}
			}
		}()
	}
	wg.Wait()
	res := out[:0]
	for _, x := range out {
		if x.Factor > 0 {
			res = append(res, x)
		}
	}
	return res
}

type tile struct {
	png []byte
	at  time.Time
}

var (
	tilesMu sync.Mutex
	tiles   = map[string]tile{}
	// bezpiecznik: po błędzie TomToma przez chwilę w ogóle do niego nie dzwonimy. inaczej każde ruszenie
	// mapą to kilkanaście kafelków → kilkanaście błędów, które i tak liczą się do limitu
	tilesDownUntil time.Time
	tilesDownErr   error
)

// po złym zapytaniu / kluczu (4xx) samo się nie naprawi - długa przerwa. 429 i 5xx to chwilowe.
const (
	tilesPauseBad   = time.Hour
	tilesPauseFlaky = 2 * time.Minute
)

// ErrTilesDown - TomTom niedawno odpowiedział błędem, czekamy z kolejnymi zapytaniami.
var ErrTilesDown = errors.New("kafelki ruchu wstrzymane po błędzie TomToma")

func tilesTrip(err error, pause time.Duration) {
	tilesMu.Lock()
	tilesDownUntil, tilesDownErr = time.Now().Add(pause), err
	tilesMu.Unlock()
}

// ErrTileLimit - dzienny limit kafelków wyczerpany.
var ErrTileLimit = errors.New("limit kafelków TomTom na dziś wyczerpany")

// TrafficTile - kafelek natężenia ruchu (PNG 256 px, kolory jak w Mapach Google: zielony / pomarańczowy / czerwony).
// pamięć na 2 minuty - kilka osób i odświeżanie panelu nie zjadają limitu.
func (t *TomTom) TrafficTile(ctx context.Context, z, x, y int, dark bool) ([]byte, error) {
	if t == nil || t.Key == "" {
		return nil, errors.New("brak TOMTOM_KEY")
	}
	style := "relative0"
	if dark {
		style = "relative0-dark"
	}
	key := fmt.Sprintf("%s/%d/%d/%d", style, z, x, y)
	tilesMu.Lock()
	if c, ok := tiles[key]; ok && time.Since(c.at) < tileCacheTTL {
		tilesMu.Unlock()
		stats.Cached("tomtom-tiles")
		return c.png, nil
	}
	if time.Now().Before(tilesDownUntil) {
		err := fmt.Errorf("%w (%v), znowu spróbuję o %s", ErrTilesDown, tilesDownErr, tilesDownUntil.Format("15:04"))
		tilesMu.Unlock()
		return nil, err
	}
	tilesMu.Unlock()
	if used("tomtom-tiles") > DailyTileLimit-limitReserve {
		return nil, ErrTileLimit
	}

	u := fmt.Sprintf("%s/traffic/map/4/tile/flow/%s/%d/%d/%d.png?tileSize=256&key=%s", t.URL, style, z, x, y, t.Key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, errors.New("TomTom nie odpowiada")
	}
	defer resp.Body.Close()
	png, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("TomTom: HTTP %d", resp.StatusCode)
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
			tilesTrip(err, tilesPauseBad)
		} else {
			tilesTrip(err, tilesPauseFlaky)
		}
		log.Printf("kafelki ruchu: %v - wstrzymuję", err)
		return nil, err
	}

	tilesMu.Lock()
	if len(tiles) >= tileCacheMaxLen { // sprzątanie: najpierw przeterminowane, a jak nie pomoże - wszystko
		for k, c := range tiles {
			if time.Since(c.at) >= tileCacheTTL {
				delete(tiles, k)
			}
		}
		if len(tiles) >= tileCacheMaxLen {
			tiles = map[string]tile{}
		}
	}
	tiles[key] = tile{png, time.Now()}
	tilesMu.Unlock()
	return png, nil
}
