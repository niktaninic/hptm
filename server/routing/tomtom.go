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

// TomTom - real traffic "right now" (traffic Flow, ~2500 free requests a day). does nothing without a key.
type TomTom struct {
	URL string // https://api.tomtom.com
	Key string
}

// free TomTom limits per day (Freemium): regular requests and tiles separately. we keep some reserve.
const (
	DailyLimit      = 2500
	DailyTileLimit  = 50000
	limitReserve    = 100
	tileCacheTTL    = 2 * time.Minute
	tileCacheMaxLen = 3000
)

// used - how many went to the service today (from the dev panel counters).
func used(service string) int64 {
	_, today := stats.Today()
	c := today[service]
	return c.Requests
}

const (
	liveEvery = 5000.0 // m - how often we ask for traffic along the route
	liveMax   = 40     // max requests per ride
	// real traffic only makes sense for driving right now - for later the rush hour model stays
	liveWindow = 45 * time.Minute
)

// traffic cache per point: the same route computed again within minutes doesn't eat the TomTom limit
const flowCacheTTL = 3 * time.Minute

type flowHit struct {
	v  float64
	at time.Time
}

var (
	flowMu    sync.Mutex
	flowCache = map[string]flowHit{}
)

// flow - current / free-flow speed at a point (0...1). points rounded to ~100 m and cached for 3 min.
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
		return 0, nil // nothing certain - the model stays
	}
	return min(1, f.Current/f.FreeFlow), nil
}

// LiveFlow - traffic at route points every ~5 km, if there's a key and the drive is now. errors don't stop the computing.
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
	// points every liveEvery metres (sparser on very long routes, so we don't exceed liveMax)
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
	// circuit breaker: after a TomTom error we don't call it at all for a while. otherwise every map move
	// is a dozen tiles → a dozen errors that count towards the limit anyway
	tilesDownUntil time.Time
	tilesDownErr   error
)

// after a bad request / key (4xx) it won't fix itself - long pause. 429 and 5xx are temporary.
const (
	tilesPauseBad   = time.Hour
	tilesPauseFlaky = 2 * time.Minute
)

// ErrTilesDown - TomTom answered with an error recently, we hold off further requests.
var ErrTilesDown = errors.New("traffic tiles paused after a TomTom error")

func tilesTrip(err error, pause time.Duration) {
	tilesMu.Lock()
	tilesDownUntil, tilesDownErr = time.Now().Add(pause), err
	tilesMu.Unlock()
}

// ErrTileLimit - the daily tile limit is used up.
var ErrTileLimit = errors.New("TomTom tile limit used up for today")

// TrafficTile - a traffic tile (256 px PNG, colours like Google Maps: green / orange / red).
// cached for 2 minutes - several people and panel refreshes don't eat the limit.
func (t *TomTom) TrafficTile(ctx context.Context, z, x, y int, dark bool) ([]byte, error) {
	if t == nil || t.Key == "" {
		return nil, errors.New("no TOMTOM_KEY")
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
		err := fmt.Errorf("%w (%v), trying again at %s", ErrTilesDown, tilesDownErr, tilesDownUntil.Format("15:04"))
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
		log.Printf("traffic tiles: %v - pausing", err)
		return nil, err
	}

	tilesMu.Lock()
	if len(tiles) >= tileCacheMaxLen { // cleanup: expired first, and if that's not enough - everything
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
