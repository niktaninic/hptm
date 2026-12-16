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

// mapa Polski na własnym serwerze: wycinek z dziennego buildu Protomaps (OpenStreetMap, ODbL),
// jeden plik PMTiles, z którego serwer wycina zwykłe kafelki z/x/y (adres z wersją mapy → cache na rok
// w przeglądarce i w apce). do tego styl (ciemny/jasny), czcionki i ikony - wszystko lokalnie.
const (
	// Polska + ~30 km zapasu za granicą
	polandBBox    = "13.7,48.73,24.57,55.11"
	buildsListURL = "https://build-metadata.protomaps.dev/builds.json"
	buildsBaseURL = "https://build.protomaps.com/"
)

type mapStore struct {
	dir     string // dane: poland.pmtiles + version.json (wolumen, poza obrazem)
	assets  string // czcionki i ikony (w obrazie)
	styles  string // szablony stylów z panelu (pb_public/map)
	pmtiles string // program pmtiles (go-pmtiles)
	mu      sync.Mutex
	running bool
	lastErr string

	rdMu    sync.Mutex
	rd      *tiles.Reader // otwarty plik mapy (po aktualizacji otwierany od nowa)
	rdBuild string
}

type mapVersion struct {
	Build        string    `json:"build"`
	Size         int64     `json:"size"`
	Downloaded   time.Time `json:"downloaded"`
	DownloadTime string    `json:"download_time"`
}

func (m *mapStore) file() string { return filepath.Join(m.dir, "poland.pmtiles") }

// tag wersji w adresach kafelków: "20261214.pmtiles" → "20261214"
func (v mapVersion) tag() string { return strings.TrimSuffix(v.Build, ".pmtiles") }

// reader - otwarty plik bieżącej wersji mapy (po aktualizacji stary zamykany z opóźnieniem, bo mogą trwać odczyty)
func (m *mapStore) reader() (*tiles.Reader, mapVersion, error) {
	v, ok := m.version()
	if !ok {
		return nil, v, fmt.Errorf("mapa jeszcze się pobiera")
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

// migrateLegacy - przenosi mapę pobraną przez starą wersję (pb_data/mapa/polska.pmtiles + wersja.json),
// żeby po zmianie nazw nie ściągać całej Polski od nowa.
func (m *mapStore) migrateLegacy() {
	old := filepath.Join(filepath.Dir(m.dir), "mapa")
	if _, err := os.Stat(filepath.Join(old, "polska.pmtiles")); err != nil {
		return
	}
	if _, err := os.Stat(m.file()); err == nil {
		return
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		log.Println("mapa: przenosiny:", err)
		return
	}
	if err := os.Rename(filepath.Join(old, "polska.pmtiles"), m.file()); err != nil {
		log.Println("mapa: przenosiny:", err)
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
	log.Println("mapa: przeniesiona ze starego katalogu")
}

func (m *mapStore) version() (mapVersion, bool) {
	var v mapVersion
	b, err := os.ReadFile(filepath.Join(m.dir, "version.json"))
	if err != nil || json.Unmarshal(b, &v) != nil {
		return v, false
	}
	return v, true
}

// update - pobiera najnowszy build, jeśli jest nowszy niż nasz. nowy plik podmieniany dopiero po udanym pobraniu.
func (m *mapStore) update(ctx context.Context, force bool) error {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return fmt.Errorf("aktualizacja już trwa")
	}
	m.running = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.running = false; m.mu.Unlock() }()

	err := m.updateNow(ctx, force)
	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
		log.Println("mapa:", err)
	} else {
		m.lastErr = ""
	}
	m.mu.Unlock()
	return err
}

func (m *mapStore) updateNow(ctx context.Context, force bool) error {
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
		return fmt.Errorf("lista buildów: %v", err)
	}
	latest := builds[len(builds)-1].Key
	if v, ok := m.version(); ok && v.Build == latest && !force {
		if _, err := os.Stat(m.file()); err == nil {
			return nil
		}
	}
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(m.dir, "poland.new.pmtiles")
	_ = os.Remove(tmp)
	start := time.Now()
	log.Printf("mapa: pobieram %s (Polska)...", latest)
	bbox := polandBBox
	if b := os.Getenv("MAP_BBOX"); b != "" {
		bbox = b // testy: mały wycinek
	}
	cmd := exec.CommandContext(ctx, m.pmtiles, "extract", buildsBaseURL+latest, tmp, "--bbox="+bbox, "--download-threads=4")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("pmtiles extract: %w", err)
	}
	st, err := os.Stat(tmp)
	if err != nil || (st.Size() < 100<<20 && os.Getenv("MAP_BBOX") == "") {
		_ = os.Remove(tmp)
		return fmt.Errorf("podejrzanie mały plik mapy")
	}
	if err := os.Rename(tmp, m.file()); err != nil {
		return err
	}
	v := mapVersion{Build: latest, Size: st.Size(), Downloaded: time.Now(), DownloadTime: time.Since(start).Round(time.Second).String()}
	b, _ := json.Marshal(v)
	_ = os.WriteFile(filepath.Join(m.dir, "version.json"), b, 0o644)
	log.Printf("mapa: gotowe %s, %d MB w %s", latest, st.Size()>>20, v.DownloadTime)
	return nil
}

// adres serwera z zapytania (za bramą: X-Forwarded-Proto)
func requestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

func (m *mapStore) register(se *core.ServeEvent) {
	// kafelki wektorowe: wersja mapy w adresie, więc wolno je trzymać w cache „na zawsze”;
	// w pliku są już spakowane gzipem - oddajemy je tak, jak leżą (prawie każdy klient przyjmuje gzip)
	se.Router.GET("/map/tiles/{ver}/{z}/{x}/{y}", func(e *core.RequestEvent) error {
		rd, v, err := m.reader()
		if err != nil {
			return e.NotFoundError("mapa jeszcze się pobiera", nil)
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
			h.Set("Cache-Control", "public, max-age=300") // stary styl w kliencie - dostaje bieżącą mapę, krótko
		}
		b, err := rd.Tile(uint8(z), uint32(x), uint32(y))
		if err != nil {
			return e.InternalServerError("", err)
		}
		if b == nil {
			return e.NoContent(http.StatusNoContent) // pusto (morze, za granicą) - MapLibre rysuje nic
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

	// styl z adresem tego serwera i wersją mapy (te same pliki działają w dev, w panelu i w apce)
	se.Router.GET("/map/style/{name}", func(e *core.RequestEvent) error {
		name := strings.TrimSuffix(e.Request.PathValue("name"), ".json")
		if name != "dark" && name != "light" {
			return e.NotFoundError("", nil)
		}
		b, err := os.ReadFile(filepath.Join(m.styles, "style-"+name+".json"))
		if err != nil {
			return e.NotFoundError("brak stylu", nil)
		}
		rd, v, err := m.reader()
		if err != nil {
			return e.NotFoundError("mapa jeszcze się pobiera", nil)
		}
		base := requestBaseURL(e.Request)
		var style map[string]any
		if err := json.Unmarshal([]byte(strings.ReplaceAll(string(b), "{{BASE_URL}}", base)), &style); err != nil {
			return e.InternalServerError("", err)
		}
		hd := rd.Header
		style["sources"] = map[string]any{"protomaps": map[string]any{
			"type":        "vector",
			"tiles":       []string{base + "/map/tiles/" + v.tag() + "/{z}/{x}/{y}.mvt"},
			"minzoom":     hd.MinZoom,
			"maxzoom":     hd.MaxZoom,
			"bounds":      []float64{hd.MinLon, hd.MinLat, hd.MaxLon, hd.MaxLat}, // poza Polską nie pyta o kafelki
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

	// czcionki (glify) i ikony - niezmienne, długi cache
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
		v, ok := m.version()
		m.mu.Lock()
		defer m.mu.Unlock()
		return e.JSON(http.StatusOK, map[string]any{"available": ok, "version": v, "updating": m.running, "error": m.lastErr})
	})
}
