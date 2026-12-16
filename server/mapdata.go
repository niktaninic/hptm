package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"hptm/server/stats"
	"hptm/server/tiles"
)

// map on your own server: a cut-out of the daily Protomaps build (OpenStreetMap, ODbL),
// one PMTiles file the server serves as plain z/x/y tiles (url with the map version → a year of cache
// in the browser and the app). plus the style (dark/light), fonts and icons - all local.
const (
	buildsListURL = "https://build-metadata.protomaps.dev/builds.json"
	buildsBaseURL = "https://build.protomaps.com/"
)

type mapStore struct {
	dir     string // data: map.pmtiles + version.json + config.json (volume, outside the image)
	assets  string // fonts and icons (in the image)
	styles  string // style templates from the panel (pb_public/map)
	pmtiles string // the pmtiles program (go-pmtiles)
	mu      sync.Mutex
	running bool
	lastErr string
	cancel  context.CancelFunc // stops a running download (map switched off / another region picked)

	rdMu    sync.Mutex
	rd      *tiles.Reader // open map file (reopened after an update)
	rdBuild string
}

type mapVersion struct {
	Build        string    `json:"build"`
	Region       string    `json:"region,omitempty"` // bbox it was cut to; empty = Poland from older versions
	Size         int64     `json:"size"`
	Downloaded   time.Time `json:"downloaded"`
	DownloadTime string    `json:"download_time"`
}

func (m *mapStore) file() string { return filepath.Join(m.dir, "map.pmtiles") }

// legacyPoland - the region older versions always downloaded (Poland + ~30 km), for version.json without one
const legacyPoland = "13.7,48.73,24.57,55.11"

func (v mapVersion) region() string {
	if v.Region == "" {
		return legacyPoland
	}
	return v.Region
}

// version tag in tile urls: "20261214.pmtiles" → "20261214"
func (v mapVersion) tag() string { return strings.TrimSuffix(v.Build, ".pmtiles") }

// reader - open file of the current map version (the old one closes with a delay, reads may still be running)
func (m *mapStore) reader() (*tiles.Reader, mapVersion, error) {
	v, ok := m.version()
	if !ok {
		return nil, v, fmt.Errorf("map is still downloading")
	}
	m.rdMu.Lock()
	defer m.rdMu.Unlock()
	if m.rd != nil && m.rdBuild == v.Build {
		return m.rd, v, nil
	}
	rd, err := tiles.Open(m.file())
	if err != nil {
		return nil, v, err
	}
	if old := m.rd; old != nil {
		time.AfterFunc(time.Minute, func() { old.Close() })
	}
	m.rd, m.rdBuild = rd, v.Build
	return rd, v, nil
}

// migrateLegacy - moves a map downloaded by an old version (pb_data/mapa/polska.pmtiles + wersja.json),
// so renaming things doesn't mean downloading the whole country again.
func (m *mapStore) migrateLegacy() {
	// poland.pmtiles → map.pmtiles (since the map can be any country)
	if _, err := os.Stat(m.file()); err != nil {
		if err := os.Rename(filepath.Join(m.dir, "poland.pmtiles"), m.file()); err == nil {
			log.Println("map: poland.pmtiles renamed to map.pmtiles")
		}
	}
	old := filepath.Join(filepath.Dir(m.dir), "mapa")
	if _, err := os.Stat(filepath.Join(old, "polska.pmtiles")); err != nil {
		return
	}
	if _, err := os.Stat(m.file()); err == nil {
		return
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		log.Println("map: moving:", err)
		return
	}
	if err := os.Rename(filepath.Join(old, "polska.pmtiles"), m.file()); err != nil {
		log.Println("map: moving:", err)
		return
	}
	var ov struct {
		Build   string    `json:"build"`
		Size    int64     `json:"rozmiar"`
		Fetched time.Time `json:"pobrana"`
		Took    string    `json:"czas_pobierania"`
	}
	if b, err := os.ReadFile(filepath.Join(old, "wersja.json")); err == nil && json.Unmarshal(b, &ov) == nil {
		b, _ := json.Marshal(mapVersion{Build: ov.Build, Size: ov.Size, Downloaded: ov.Fetched, DownloadTime: ov.Took})
		_ = os.WriteFile(filepath.Join(m.dir, "version.json"), b, 0o644)
	}
	_ = os.RemoveAll(old)
	log.Println("map: moved from the old directory")
}

func (m *mapStore) version() (mapVersion, bool) {
	var v mapVersion
	b, err := os.ReadFile(filepath.Join(m.dir, "version.json"))
	if err != nil || json.Unmarshal(b, &v) != nil {
		return v, false
	}
	return v, true
}

// update - downloads the newest build if it's newer than ours. the new file replaces the old one only after a full download.
func (m *mapStore) update(ctx context.Context, force bool) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return fmt.Errorf("update already running")
	}
	m.running = true
	ctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.running = false; m.cancel = nil; m.mu.Unlock(); cancel() }()

	err := m.updateNow(ctx, force)
	m.mu.Lock()
	if err != nil && ctx.Err() == nil {
		m.lastErr = err.Error()
		log.Println("map:", err)
	} else if err == nil {
		m.lastErr = ""
	}
	m.mu.Unlock()
	return err
}

func (m *mapStore) updateNow(ctx context.Context, force bool) error {
	cfg := m.config()
	region := cfg.region()
	if b := os.Getenv("MAP_BBOX"); b != "" {
		region = b // tests: a tiny box
	}
	if region == "" {
		return nil // map switched off
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, buildsListURL, nil)
	req.Header.Set("User-Agent", "hptm/0.1")
	resp, err := stats.Client(5 * time.Minute).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var builds []struct {
		Key string `json:"key"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&builds); err != nil || len(builds) == 0 {
		return fmt.Errorf("build list: %v", err)
	}
	latest := builds[len(builds)-1].Key
	if v, ok := m.version(); ok && v.Build == latest && v.region() == region && !force {
		if _, err := os.Stat(m.file()); err == nil {
			return nil
		}
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(m.dir, "map.new.pmtiles")
	_ = os.Remove(tmp)
	start := time.Now()
	log.Printf("map: downloading %s (%s %s)...", latest, cfg.Country, region)
	cmd := exec.CommandContext(ctx, m.pmtiles, "extract", buildsBaseURL+latest, tmp, "--bbox="+region, "--download-threads=4")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("pmtiles extract: %w", err)
	}
	st, err := os.Stat(tmp)
	if err != nil || st.Size() < 64<<10 {
		_ = os.Remove(tmp)
		return fmt.Errorf("suspiciously small map file")
	}
	if err := os.Rename(tmp, m.file()); err != nil {
		return err
	}
	v := mapVersion{Build: latest, Region: region, Size: st.Size(), Downloaded: time.Now(), DownloadTime: time.Since(start).Round(time.Second).String()}
	b, _ := json.Marshal(v)
	_ = os.WriteFile(filepath.Join(m.dir, "version.json"), b, 0o644)
	log.Printf("map: done %s, %d MB in %s", latest, st.Size()>>20, v.DownloadTime)
	return nil
}

// server address from the request (behind a gateway: X-Forwarded-Proto)
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (m *mapStore) register(se *core.ServeEvent) {
	// vector tiles: map version in the url, so they may be cached "forever";
	// they're gzipped in the file already - served as they are (nearly every client accepts gzip)
	se.Router.GET("/map/tiles/{ver}/{z}/{x}/{y}", func(e *core.RequestEvent) error {
		rd, v, err := m.reader()
		if err != nil {
			return e.NotFoundError(tr(e.Request, "mapa jeszcze się pobiera", "map is still downloading"), nil)
		}
		z, err1 := strconv.ParseUint(e.Request.PathValue("z"), 10, 8)
		x, err2 := strconv.ParseUint(e.Request.PathValue("x"), 10, 32)
		y, err3 := strconv.ParseUint(strings.TrimSuffix(e.Request.PathValue("y"), ".mvt"), 10, 32)
		if err1 != nil || err2 != nil || err3 != nil {
			return e.NotFoundError("", nil)
		}
		h := e.Response.Header()
		if e.Request.PathValue("ver") == v.tag() {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "public, max-age=300") // old style in the client - gets the current map, briefly
		}
		b, err := rd.Tile(uint8(z), uint32(x), uint32(y))
		if err != nil {
			return e.InternalServerError("", err)
		}
		if b == nil {
			return e.NoContent(http.StatusNoContent) // empty (sea, outside the area) - MapLibre draws nothing
		}
		h.Set("Content-Type", "application/vnd.mapbox-vector-tile")
		h.Set("Vary", "Accept-Encoding")
		if rd.Header.TileCompression == tiles.CompressionGzip {
			if !strings.Contains(e.Request.Header.Get("Accept-Encoding"), "gzip") {
				zr, err := gzip.NewReader(bytes.NewReader(b))
				if err != nil {
					return e.InternalServerError("", err)
				}
				defer zr.Close()
				return e.Stream(http.StatusOK, "application/vnd.mapbox-vector-tile", zr)
			}
			h.Set("Content-Encoding", "gzip")
		}
		return e.Blob(http.StatusOK, "application/vnd.mapbox-vector-tile", b)
	})

	// style with this server's address and map version (same files work in dev, the panel and the app)
	se.Router.GET("/map/style/{name}", func(e *core.RequestEvent) error {
		name := strings.TrimSuffix(e.Request.PathValue("name"), ".json")
		if name != "dark" && name != "light" {
			return e.NotFoundError("", nil)
		}
		b, err := os.ReadFile(filepath.Join(m.styles, "style-"+name+".json"))
		if err != nil {
			return e.NotFoundError("no style", nil)
		}
		base := requestBaseURL(e.Request)
		var style map[string]any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(string(b), "{{BASE_URL}}", base)), &style); err != nil {
			return e.InternalServerError("", err)
		}
		rd, v, err := m.reader()
		if err != nil {
			// no local map (switched off or still downloading) - CARTO raster tiles, our fonts and icons
			e.Response.Header().Set("Cache-Control", "no-cache")
			return e.JSON(http.StatusOK, fallbackStyle(style, name))
		}
		hd := rd.Header
		style["sources"] = map[string]any{"protomaps": map[string]any{
			"type":        "vector",
			"tiles":       []string{base + "/map/tiles/" + v.tag() + "/{z}/{x}/{y}.mvt"},
			"minzoom":     hd.MinZoom,
			"maxzoom":     hd.MaxZoom,
			"bounds":      []float64{hd.MinLon, hd.MinLat, hd.MaxLon, hd.MaxLat}, // no tile requests outside the downloaded area
			"attribution": `<a href="https://protomaps.com">Protomaps</a> © <a href="https://openstreetmap.org/copyright">OpenStreetMap</a>`,
		}}
		etag := `"` + v.tag() + "-" + name + "-" + strconv.FormatInt(int64(len(b)), 36) + `"`
		e.Response.Header().Set("ETag", etag)
		e.Response.Header().Set("Cache-Control", "public, max-age=300, stale-while-revalidate=86400")
		if e.Request.Header.Get("If-None-Match") == etag {
			return e.NoContent(http.StatusNotModified)
		}
		return e.JSON(http.StatusOK, style)
	})

	// fonts (glyphs) and icons - immutable, long cache
	assets := http.StripPrefix("/map/assets/", http.FileServer(http.Dir(m.assets)))
	se.Router.GET("/map/assets/{path...}", func(e *core.RequestEvent) error {
		e.Response.Header().Set("Cache-Control", "public, max-age=2592000, stale-while-revalidate=31536000")
		assets.ServeHTTP(e.Response, e.Request)
		return nil
	})

	se.Router.POST("/api/hptm/map/update", func(e *core.RequestEvent) error {
		go m.update(context.Background(), true)
		return e.JSON(http.StatusAccepted, map[string]any{"ok": true})
	}).Bind(apis.RequireSuperuserAuth())

	se.Router.GET("/api/hptm/map", func(e *core.RequestEvent) error {
		return e.JSON(http.StatusOK, m.status())
	})

	// country list for the panel's picker (names and boxes; the panel translates names itself)
	se.Router.GET("/api/hptm/map/countries", func(e *core.RequestEvent) error {
		e.Response.Header().Set("Cache-Control", "public, max-age=86400")
		return e.Blob(http.StatusOK, "application/json", countriesJSON)
	}).Bind(apis.RequireSuperuserAuth())

	// off / country / bbox. off stops a running download and deletes the file (it's GBs); anything else
	// starts a download right away. the old map keeps serving until the new one is complete.
	se.Router.POST("/api/hptm/map/config", func(e *core.RequestEvent) error {
		var c mapConfig
		if err := e.BindBody(&c); err != nil {
			return e.BadRequestError("bad map config", err)
		}
		if err := c.validate(); err != nil {
			return e.BadRequestError(err.Error(), nil)
		}
		if err := m.saveConfig(c); err != nil {
			return e.InternalServerError("", err)
		}
		m.mu.Lock()
		if m.cancel != nil {
			m.cancel()
		}
		m.mu.Unlock()
		if c.Mode == "off" {
			m.remove()
		} else if v, ok := m.version(); !ok || v.region() != c.region() {
			go func() {
				// the cancelled download needs a moment to let go of the lock
				for i := 0; i < 50 && m.isRunning(); i++ {
					time.Sleep(100 * time.Millisecond)
				}
				m.update(context.Background(), true)
			}()
		}
		return e.JSON(http.StatusOK, m.status())
	}).Bind(apis.RequireSuperuserAuth())
}

func (m *mapStore) isRunning() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running
}

func (m *mapStore) status() map[string]any {
	v, ok := m.version()
	m.mu.Lock()
	defer m.mu.Unlock()
	return map[string]any{"available": ok, "version": v, "updating": m.running, "error": m.lastErr, "config": m.config(), "region": m.config().region()}
}

// remove - map switched off: close the reader and delete the file
func (m *mapStore) remove() {
	m.rdMu.Lock()
	if m.rd != nil {
		old := m.rd
		m.rd, m.rdBuild = nil, ""
		time.AfterFunc(time.Minute, func() { old.Close() })
	}
	m.rdMu.Unlock()
	_ = os.Remove(filepath.Join(m.dir, "version.json"))
	_ = os.Remove(m.file())
	_ = os.Remove(filepath.Join(m.dir, "map.new.pmtiles"))
	m.mu.Lock()
	m.lastErr = ""
	m.mu.Unlock()
	log.Println("map: switched off, file deleted")
}

// fallbackStyle - same style shell (fonts, icons) with CARTO raster tiles instead of our vector map.
// positron for light, dark matter for dark. free without a key for light use, attribution required.
func fallbackStyle(tmpl map[string]any, name string) map[string]any {
	variant := "light_all"
	bg := "#f2f2f0"
	if name == "dark" {
		variant, bg = "dark_all", "#0e0e0e"
	}
	tiles := make([]string, 0, 4)
	for _, sub := range []string{"a", "b", "c", "d"} {
		tiles = append(tiles, "https://"+sub+".basemaps.cartocdn.com/"+variant+"/{z}/{x}/{y}@2x.png")
	}
	style := map[string]any{"version": 8, "name": "carto-" + name}
	for _, k := range []string{"glyphs", "sprite"} {
		if v, ok := tmpl[k]; ok {
			style[k] = v
		}
	}
	style["sources"] = map[string]any{"carto": map[string]any{
		"type": "raster", "tiles": tiles, "tileSize": 256, "maxzoom": 20,
		"attribution": `© <a href="https://openstreetmap.org/copyright">OpenStreetMap</a> © <a href="https://carto.com/attributions">CARTO</a>`,
	}}
	style["layers"] = []any{
		map[string]any{"id": "background", "type": "background", "paint": map[string]any{"background-color": bg}},
		map[string]any{"id": "carto", "type": "raster", "source": "carto"},
	}
	return style
}
