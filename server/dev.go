package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	pbrouter "github.com/pocketbase/pocketbase/tools/router"
	"github.com/pocketbase/pocketbase/tools/types"

	"hptm/server/engine"
	"hptm/server/routing"
	"hptm/server/stats"
)

// testPoints - Warszawa → Piaseczno, do sprawdzania routerów.
var testPoints = []engine.Point{{Lat: 52.2297, Lon: 21.0122}, {Lat: 52.0738, Lon: 21.0237}}

// wersja z builda (deploy.sh → Dockerfile → -ldflags -X).
var (
	version = "dev"
	builtAt = ""
)

// idRe - identyfikatory rekordów w ścieżkach zamieniamy na {id}, żeby liczniki szły po trasach, nie po rekordach.
var idRe = regexp.MustCompile(`/[a-z0-9]{15}(/|$)`)

// countIncoming - licznik zapytań przychodzących (API i mapa; statyczne pliki panelu razem jako „panel”).
func countIncoming(se *core.ServeEvent) {
	se.Router.BindFunc(func(e *core.RequestEvent) error {
		start := time.Now()
		err := e.Next()
		p := e.Request.URL.Path
		var route string
		switch {
		case strings.HasPrefix(p, "/api/realtime"):
			route = "realtime"
		case strings.HasPrefix(p, "/api/"):
			route = e.Request.Method + " " + idRe.ReplaceAllString(p, "/{id}$1")
		case strings.HasPrefix(p, "/map/traffic/"):
			route = "GET /map/traffic/{z}/{x}/{y}"
		case strings.HasPrefix(p, "/map/tiles/"):
			route = "GET /map/tiles/{wersja}/{z}/{x}/{y}"
		case strings.HasPrefix(p, "/map/assets/"):
			route = "GET /map/assets/..."
		case strings.HasPrefix(p, "/map/"):
			route = e.Request.Method + " " + p
		default:
			route = "panel (pliki)"
		}
		status := e.Status()
		if err != nil && status < 400 {
			status = 500
			var ae *pbrouter.ApiError
			if errors.As(err, &ae) {
				status = ae.Status
			}
		}
		if route != "realtime" { // połączenie SSE trwa minutami - zaburzałoby czasy
			stats.In(route, status, time.Since(start), 0)
		} else {
			stats.In(route, status, 0, 0)
		}
		return err
	})
}

// persistStats - dzisiejsze liczniki usług do kolekcji „stats” (co minutę), po starcie wczytuje dzisiejsze.
func persistStats(app core.App) {
	day := time.Now().In(warsawLoc()).Format("2006-01-02")
	if recs, err := app.FindRecordsByFilter("stats", "day = {:d}", "", 0, 0, dbx.Params{"d": day}); err == nil {
		m := map[string]stats.Counter{}
		for _, r := range recs {
			var c stats.Counter
			if r.UnmarshalJSONField("data", &c) == nil {
				m[r.GetString("service")] = c
			}
		}
		stats.Restore(day, m)
	}
	t := time.NewTicker(time.Minute)
	go func() {
		for range t.C {
			flushStats(app)
		}
	}()
}

func flushStats(app core.App) {
	day, m := stats.Today()
	col, err := app.FindCollectionByNameOrId("stats")
	if err != nil {
		return
	}
	for svc, c := range m {
		rec, err := app.FindFirstRecordByFilter("stats", "day = {:d} && service = {:s}", dbx.Params{"d": day, "s": svc})
		if err != nil {
			rec = core.NewRecord(col)
			rec.Set("day", day)
			rec.Set("service", svc)
		}
		b, _ := json.Marshal(c)
		rec.Set("data", types.JSONRaw(b))
		if err := app.Save(rec); err != nil {
			log.Println("stats:", err)
		}
	}
}

func warsawLoc() *time.Location {
	l, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		return time.Local
	}
	return l
}

func dirSize(p string) int64 {
	var n int64
	_ = filepath.Walk(p, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			n += fi.Size()
		}
		return nil
	})
	return n
}

func fileSize(p string) int64 {
	st, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return st.Size()
}

// registerDev - panel deweloperski: GET /api/hptm/dev (wszystko naraz) i kilka akcji.
func registerDev(se *core.ServeEvent, router *routing.Router, maps *mapStore, baseURL string) {
	g := se.Router.Group("/api/hptm/dev")
	g.Bind(apis.RequireSuperuserAuth())

	g.GET("", func(e *core.RequestEvent) error {
		app := e.App
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		snap := stats.Get()

		count := func(table string) int64 {
			var n int64
			_ = app.DB().NewQuery("SELECT COUNT(*) FROM " + table).Row(&n)
			return n
		}
		type kindCount struct {
			Kind  string `db:"kind" json:"kind"`
			Count int64  `db:"n" json:"count"`
		}
		var cache []kindCount
		_ = app.DB().NewQuery("SELECT kind, COUNT(*) AS n FROM cache GROUP BY kind").All(&cache)

		// historia dzienna usług (30 dni)
		type day struct {
			Day     string                   `json:"day"`
			Service map[string]stats.Counter `json:"services"`
		}
		var history []day
		if recs, err := app.FindRecordsByFilter("stats", "day >= {:d}", "day", 0, 0,
			dbx.Params{"d": time.Now().AddDate(0, 0, -30).Format("2006-01-02")}); err == nil {
			idx := map[string]int{}
			for _, r := range recs {
				d := r.GetString("day")
				i, ok := idx[d]
				if !ok {
					history = append(history, day{Day: d, Service: map[string]stats.Counter{}})
					i = len(history) - 1
					idx[d] = i
				}
				var c stats.Counter
				if r.UnmarshalJSONField("data", &c) == nil {
					history[i].Service[r.GetString("service")] = c
				}
			}
		}
		// dzisiejsze z pamięci (świeższe niż zapis co minutę)
		if len(history) == 0 || history[len(history)-1].Day != snap.Day {
			history = append(history, day{Day: snap.Day})
		}
		history[len(history)-1].Service = snap.OutToday

		// ostatnie ostrzeżenia i błędy z logów PocketBase
		var logs []*core.Log
		_ = app.LogQuery().AndWhere(dbx.NewExp("level >= 4")).OrderBy("created DESC").Limit(40).All(&logs)

		devs, _ := app.FindRecordsByFilter("devices", "", "-last_seen", 50, 0)
		devices := make([]map[string]any, 0, len(devs))
		for _, d := range devs {
			devices = append(devices, map[string]any{
				"id": d.Id, "name": d.GetString("name"), "model": d.GetString("model"), "state": d.GetString("state"),
				"ride": d.GetString("ride"), "last_seen": d.GetString("last_seen"), "scheduled": d.Get("scheduled"),
				"created": d.GetString("created"),
			})
		}

		mv, mapOK := maps.version()
		jobs := []map[string]string{}
		for _, j := range app.Cron().Jobs() {
			jobs = append(jobs, map[string]string{"id": j.Id(), "expr": j.Expression()})
		}
		dataDir := app.DataDir()

		return e.JSON(http.StatusOK, map[string]any{
			"server": map[string]any{
				"version": version, "built": builtAt, "go": runtime.Version(), "pocketbase": pocketbase.Version,
				"started": snap.Started, "uptime_s": int64(time.Since(snap.Started).Seconds()),
				"goroutines": runtime.NumGoroutine(), "mem_alloc": ms.Alloc, "mem_sys": ms.Sys, "gc": ms.NumGC,
				"cpus": runtime.NumCPU(), "now": time.Now(), "tz": time.Now().In(warsawLoc()).Format("-07:00"),
			},
			"storage": map[string]any{
				"data_db": fileSize(filepath.Join(dataDir, "data.db")), "aux_db": fileSize(filepath.Join(dataDir, "auxiliary.db")),
				"data_dir": dirSize(dataDir), "map_file": fileSize(maps.file()),
			},
			"collections": map[string]any{
				"devices": count("devices"), "rides": count("rides"), "routes": count("routes"),
				"pairings": count("pairings"), "cache": count("cache"), "stats": count("stats"), "cache_by_kind": cache,
			},
			"map":    map[string]any{"available": mapOK, "version": mv, "updating": maps.running, "error": maps.lastErr},
			"config": devConfig(router, baseURL),
			"limits": map[string]int{"tomtom": routing.DailyLimit, "tomtom-tiles": routing.DailyTileLimit},
			"out":    snap.Out, "out_today": snap.OutToday, "in": snap.In, "recent": snap.Recent, "day": snap.Day,
			"history":  history,
			"realtime": app.SubscriptionsBroker().TotalClients(),
			"devices":  devices,
			"cron":     jobs,
			"logs":     logs,
		})
	})

	// czyszczenie pamięci podręcznej jednego rodzaju (route, geocode, fuel) albo wszystkiego
	g.POST("/cache/clear", func(e *core.RequestEvent) error {
		var b struct {
			Kind string `json:"kind"`
		}
		_ = e.BindBody(&b)
		q := "DELETE FROM cache"
		params := dbx.Params{}
		if b.Kind != "" {
			q += " WHERE kind = {:k}"
			params["k"] = b.Kind
		}
		res, err := e.App.DB().NewQuery(q).Bind(params).Execute()
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		return e.JSON(http.StatusOK, map[string]any{"deleted": n})
	})

	// sprawdzenie usług: po jednym małym zapytaniu (TomTom: 1 z dziennego limitu)
	g.POST("/ping/{service}", func(e *core.RequestEvent) error {
		ctx := e.Request.Context()
		start := time.Now()
		var err error
		switch e.Request.PathValue("service") {
		case "nominatim":
			_, err = router.Geo.Search(ctx, "Warszawa")
		case "valhalla":
			_, err = router.Valhalla.Route(ctx, testPoints)
		case "graphhopper":
			if router.GH.Key == "" {
				return e.BadRequestError("brak GRAPHHOPPER_KEY", nil)
			}
			_, err = router.GH.Route(ctx, testPoints)
		case "tomtom":
			if router.TomTom.Key == "" {
				return e.BadRequestError("brak TOMTOM_KEY", nil)
			}
			_, err = router.TomTom.TrafficTile(ctx, 10, 571, 337, false) // warszawa
		case "overpass":
			_, err = router.Overpass.FuelAlong(ctx, [][2]float64{{52.2297, 21.0122}, {52.24, 21.02}})
		default:
			return e.NotFoundError("nieznana usługa", nil)
		}
		res := map[string]any{"ok": err == nil, "ms": time.Since(start).Milliseconds()}
		if err != nil {
			res["error"] = err.Error()
		}
		return e.JSON(http.StatusOK, res)
	})
}

func devConfig(r *routing.Router, baseURL string) map[string]any {
	host := func(u string) string {
		if i := strings.Index(u, "://"); i >= 0 {
			u = u[i+3:]
		}
		if i := strings.IndexAny(u, "/?"); i >= 0 {
			u = u[:i]
		}
		return u
	}
	ov := []string{}
	for _, u := range r.Overpass.URLs {
		ov = append(ov, host(u))
	}
	return map[string]any{
		"hptm_url":        baseURL,
		"graphhopper":     map[string]any{"key": r.GH.Key != "", "host": host(r.GH.URL)},
		"valhalla":        map[string]any{"host": host(r.Valhalla.URL)},
		"nominatim":       map[string]any{"host": host(r.Geo.URL)},
		"tomtom":          map[string]any{"key": r.TomTom.Key != "", "host": host(r.TomTom.URL)},
		"overpass":        map[string]any{"hosts": ov},
		"map_auto_update": os.Getenv("MAP_DISABLE") == "",
		"map_bbox":        os.Getenv("MAP_BBOX"),
		"max_parallel":    strconv.Itoa(cap(computing)),
	}
}
