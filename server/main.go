// serwer HPTM: PocketBase (konta urządzeń, zapisane trasy, realtime) + liczenie tras i przebiegów jazdy.
package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"

	"hptm/server/routing"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func main() {
	app := pocketbase.New()

	router := &routing.Router{
		GH:       &routing.GraphHopper{URL: env("GRAPHHOPPER_URL", "https://graphhopper.com/api/1"), Key: os.Getenv("GRAPHHOPPER_KEY")},
		Valhalla: &routing.Valhalla{URL: env("VALHALLA_URL", "https://valhalla1.openstreetmap.de")},
		Geo:      &routing.Nominatim{URL: env("NOMINATIM_URL", "https://nominatim.openstreetmap.org")},
		TomTom:   &routing.TomTom{URL: env("TOMTOM_URL", "https://api.tomtom.com"), Key: os.Getenv("TOMTOM_KEY")},
		Overpass: &routing.Overpass{URLs: strings.Split(env("OVERPASS_URL", "https://overpass-api.de/api/interpreter,https://overpass.private.coffee/api/interpreter,https://maps.mail.ru/osm/tools/overpass/api/interpreter"), ",")},
		Cache:    pbCache{app},
	}
	baseURL := env("HPTM_URL", "http://localhost:8090")
	publicDir := env("PUBLIC_DIR", "/pb/pb_public")
	maps := &mapStore{
		dir:     env("MAP_DIR", "/pb/pb_data/map"),
		assets:  env("MAP_ASSETS", "/pb/map-assets"),
		styles:  filepath.Join(publicDir, "map"),
		pmtiles: env("PMTILES_BIN", "/pb/pmtiles"),
	}
	mapsOn := os.Getenv("MAP_DISABLE") == ""

	watchDevices(app)

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		hardenSettings(se.App)
		registerWeb(se)
		countIncoming(se)
		registerAPI(se, router, baseURL)
		registerExtras(se)
		registerDev(se, router, maps, baseURL)
		persistStats(se.App)
		maps.register(se)
		maps.migrateLegacy()
		// pierwsze uruchomienie (albo brak pliku) - mapa pobiera się w tle
		if _, ok := maps.version(); !ok && mapsOn {
			go maps.update(context.Background(), false)
		}
		// panel www - statyczne pliki z PUBLIC_DIR; PocketBase jako biblioteka nie ma flagi --publicDir
		if isDir(publicDir) {
			se.Router.GET("/{path...}", apis.Static(os.DirFS(publicDir), true))
		}
		// zaplanowane starty - sprawdzane co 5 s
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for range t.C {
				runSchedules(se.App)
			}
		}()
		if router.TomTom.Key == "" {
			log.Println("TOMTOM_KEY pusty - ruch tylko z modelu godzin szczytu")
		}
		if router.GH.Key == "" {
			log.Println("GRAPHHOPPER_KEY pusty - trasy tylko z Valhalli")
		}
		return se.Next()
	})

	// sprzątanie: stara pamięć tras (90 dni), stare przebiegi (60 dni), zużyte kody parowania
	app.Cron().MustAdd("cleanup", "30 4 * * *", func() {
		for table, days := range map[string]int{"cache": 90, "rides": 60, "pairings": 1} {
			col := "created"
			if table == "cache" {
				col = "updated"
			}
			cutoff := types.NowDateTime().AddDate(0, 0, -days).String()
			if _, err := app.DB().NewQuery("DELETE FROM " + table + " WHERE " + col + " < {:c}").Bind(dbx.Params{"c": cutoff}).Execute(); err != nil {
				log.Println("sprzątanie", table, err)
			}
		}
	})

	// nowa mapa raz w tygodniu (niedziela 3:15); pobiera tylko, gdy jest nowszy build
	app.Cron().MustAdd("map", "15 3 * * 0", func() {
		if mapsOn {
			_ = maps.update(context.Background(), false)
		}
	})

	if err := app.Start(); err != nil {
		log.Fatal(err)
	}
}
