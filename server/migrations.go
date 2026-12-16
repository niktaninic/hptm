package main

import (
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

// kolekcje HPTM. reguły: nil = tylko administrator (panel), urządzenia (konta w „devices”) widzą swoje.
// migracja 1 tworzy pierwotne (polskie) kolekcje - jest już wykonana na produkcji, więc zostaje bez zmian
// w działaniu; migracja 2 przemianowuje wszystko na angielski.
func init() {
	core.AppMigrations.Register(func(app core.App) error {
		authed := types.Pointer("@request.auth.id != ''")

		cache := core.NewBaseCollection("pamiec")
		cache.Fields.Add(
			&core.TextField{Name: "klucz", Required: true, Max: 200},
			&core.TextField{Name: "rodzaj", Max: 20},
			&core.JSONField{Name: "dane", MaxSize: 50 << 20},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		cache.AddIndex("idx_pamiec_klucz", true, "klucz", "")
		cache.AddIndex("idx_pamiec_updated", false, "updated", "")
		if err := app.Save(cache); err != nil {
			return err
		}

		devices := core.NewAuthCollection("urzadzenia")
		devices.PasswordAuth.Enabled = false
		devices.AuthToken.Duration = 365 * 24 * 3600
		devices.ListRule = types.Pointer("id = @request.auth.id")
		devices.ViewRule = types.Pointer("id = @request.auth.id")
		devices.Fields.Add(
			&core.TextField{Name: "nazwa", Max: 80},
			&core.TextField{Name: "model", Max: 120},
			&core.JSONField{Name: "polecenie", MaxSize: 4096},
			&core.JSONField{Name: "pozycja", MaxSize: 4096},
			&core.TextField{Name: "stan", Max: 20},
			&core.TextField{Name: "przebieg", Max: 30},
			&core.DateField{Name: "widziane"},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		if err := app.Save(devices); err != nil {
			return err
		}

		pairings := core.NewBaseCollection("parowania")
		pairings.Fields.Add(
			&core.TextField{Name: "kod", Required: true, Max: 12},
			&core.DateField{Name: "wygasa", Required: true},
			&core.BoolField{Name: "uzyty"},
			&core.AutodateField{Name: "created", OnCreate: true},
		)
		pairings.AddIndex("idx_parowania_kod", true, "kod", "")
		if err := app.Save(pairings); err != nil {
			return err
		}

		routes := core.NewBaseCollection("trasy")
		routes.ListRule, routes.ViewRule, routes.CreateRule, routes.UpdateRule, routes.DeleteRule =
			authed, authed, authed, authed, authed
		routes.Fields.Add(
			&core.TextField{Name: "nazwa", Required: true, Max: 120},
			&core.JSONField{Name: "punkty", Required: true, MaxSize: 64 << 10},
			&core.JSONField{Name: "ustawienia", MaxSize: 16 << 10},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		if err := app.Save(routes); err != nil {
			return err
		}

		rides := core.NewBaseCollection("przebiegi")
		rides.ListRule, rides.ViewRule = authed, authed
		rides.Fields.Add(
			&core.TextField{Name: "nazwa", Max: 200},
			&core.JSONField{Name: "zlecenie", MaxSize: 64 << 10},
			&core.JSONField{Name: "podsumowanie", MaxSize: 4096},
			&core.JSONField{Name: "linia", MaxSize: 4 << 20},
			&core.JSONField{Name: "dane", MaxSize: 100 << 20, Hidden: true},
			&core.AutodateField{Name: "created", OnCreate: true},
		)
		rides.AddIndex("idx_przebiegi_created", false, "created", "")
		return app.Save(rides)
	}, func(app core.App) error {
		for _, n := range []string{"przebiegi", "trasy", "parowania", "urzadzenia", "pamiec"} {
			if c, err := app.FindCollectionByNameOrId(n); err == nil {
				if err := app.Delete(c); err != nil {
					return err
				}
			}
		}
		return nil
	}, "1_kolekcje.go")

	core.AppMigrations.Register(func(app core.App) error {
		// dane w starym formacie: pamięć i przebiegi liczą się od nowa, kody parowania i tak są jednorazowe
		for _, t := range []string{"pamiec", "przebiegi", "parowania"} {
			if _, err := app.DB().NewQuery("DELETE FROM " + t).Execute(); err != nil {
				return err
			}
		}
		renames := []struct {
			from, to string
			fields   map[string]string
			indexes  [][3]string // nazwa, unikalny ("1"), kolumna
		}{
			{"pamiec", "cache", map[string]string{"klucz": "key", "rodzaj": "kind", "dane": "data"},
				[][3]string{{"idx_cache_key", "1", "key"}, {"idx_cache_updated", "", "updated"}}},
			{"urzadzenia", "devices", map[string]string{"nazwa": "name", "polecenie": "command", "pozycja": "position",
				"stan": "state", "przebieg": "ride", "widziane": "last_seen"}, nil},
			{"parowania", "pairings", map[string]string{"kod": "code", "wygasa": "expires", "uzyty": "used"},
				[][3]string{{"idx_pairings_code", "1", "code"}}},
			{"trasy", "routes", map[string]string{"nazwa": "name", "punkty": "points", "ustawienia": "settings"}, nil},
			{"przebiegi", "rides", map[string]string{"nazwa": "name", "zlecenie": "request", "podsumowanie": "summary",
				"linia": "line", "dane": "data"}, [][3]string{{"idx_rides_created", "", "created"}}},
		}
		for _, r := range renames {
			c, err := app.FindCollectionByNameOrId(r.from)
			if err != nil {
				return err
			}
			c.Name = r.to
			for old, nu := range r.fields {
				if f := c.Fields.GetByName(old); f != nil {
					f.SetName(nu)
				}
			}
			if r.indexes != nil {
				c.Indexes = nil
				for _, ix := range r.indexes {
					c.AddIndex(ix[0], ix[1] == "1", ix[2], "")
				}
			}
			if err := app.Save(c); err != nil {
				return err
			}
		}

		// telefony: stare polecenie i pozycja są w starym formacie
		devs, err := app.FindAllRecords("devices")
		if err != nil {
			return err
		}
		for _, d := range devs {
			d.Set("command", nil)
			d.Set("position", nil)
			d.Set("state", "waiting")
			d.Set("ride", "")
			if err := app.Save(d); err != nil {
				return err
			}
		}

		// zapisane trasy: punkty i ustawienia na nowe klucze
		routes, err := app.FindAllRecords("routes")
		if err != nil {
			return err
		}
		for _, r := range routes {
			var pts []map[string]any
			_ = r.UnmarshalJSONField("points", &pts)
			for _, p := range pts {
				p["name"] = p["nazwa"]
				if d := str(p["opis"]); d != "" {
					p["description"] = d
				}
				delete(p, "nazwa")
				delete(p, "opis")
			}
			var s map[string]any
			_ = r.UnmarshalJSONField("settings", &s)
			ns := map[string]any{
				"profile":    legacyProfiles[str(s["profil"])],
				"loop":       s["petla"] == true,
				"round_trip": s["powrot"] == true,
			}
			if kl, ok := s["klasy"].(map[string]any); ok {
				classes := map[string]any{}
				for k, v := range kl {
					if z, ok := v.(map[string]any); ok {
						classes[legacyClasses[k]] = map[string]any{"from": z["od"], "to": z["do"]}
					}
				}
				ns["classes"] = classes
			}
			if ns["profile"] == "" {
				ns["profile"] = "normal"
			}
			r.Set("points", pts)
			r.Set("settings", ns)
			if err := app.Save(r); err != nil {
				return err
			}
		}
		return nil
	}, nil, "2_english.go")

	// 3: zaplanowany start ({ride, at, rate}) - serwer sam wysyła „jedź” o tej godzinie
	core.AppMigrations.Register(func(app core.App) error {
		col, err := app.FindCollectionByNameOrId("devices")
		if err != nil {
			return err
		}
		col.Fields.Add(&core.JSONField{Name: "scheduled", MaxSize: 4096})
		return app.Save(col)
	}, func(app core.App) error {
		col, err := app.FindCollectionByNameOrId("devices")
		if err != nil {
			return err
		}
		col.Fields.RemoveByName("scheduled")
		return app.Save(col)
	}, "3_scheduled.go")

	// 4: dzienne liczniki usług zewnętrznych (panel deweloperski, limity TomTom)
	core.AppMigrations.Register(func(app core.App) error {
		col := core.NewBaseCollection("stats")
		col.Fields.Add(
			&core.TextField{Name: "day", Required: true, Max: 10},
			&core.TextField{Name: "service", Required: true, Max: 40},
			&core.JSONField{Name: "data", MaxSize: 4096},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		col.AddIndex("idx_stats_day_service", true, "day, service", "")
		return app.Save(col)
	}, func(app core.App) error {
		col, err := app.FindCollectionByNameOrId("stats")
		if err != nil {
			return nil
		}
		return app.Delete(col)
	}, "4_stats.go")

	// 5: wykres prędkości przebiegu, nagrane jazdy, własne profile prędkości
	core.AppMigrations.Register(func(app core.App) error {
		rides, err := app.FindCollectionByNameOrId("rides")
		if err != nil {
			return err
		}
		rides.Fields.Add(
			&core.JSONField{Name: "speed", MaxSize: 256 << 10},
			&core.BoolField{Name: "recorded"},
		)
		if err := app.Save(rides); err != nil {
			return err
		}
		authed := types.Pointer("@request.auth.id != ''")
		presets := core.NewBaseCollection("presets")
		presets.ListRule, presets.ViewRule, presets.CreateRule, presets.UpdateRule, presets.DeleteRule = authed, authed, authed, authed, authed
		presets.Fields.Add(
			&core.TextField{Name: "name", Required: true, Max: 60},
			&core.TextField{Name: "base", Required: true, Max: 20},
			&core.JSONField{Name: "classes", MaxSize: 4096},
			&core.AutodateField{Name: "created", OnCreate: true},
		)
		return app.Save(presets)
	}, func(app core.App) error {
		if col, err := app.FindCollectionByNameOrId("presets"); err == nil {
			_ = app.Delete(col)
		}
		rides, err := app.FindCollectionByNameOrId("rides")
		if err != nil {
			return err
		}
		rides.Fields.RemoveByName("speed")
		rides.Fields.RemoveByName("recorded")
		return app.Save(rides)
	}, "5_speed_recorded_presets.go")

	// 6: właściciel tras, profili i przebiegów + telefony „moje” (trusted) i „cudze”.
	// wszystko, co już jest, zostaje wspólne (owner pusty), a sparowane do tej pory telefony to „moje”.
	core.AppMigrations.Register(func(app core.App) error {
		for _, name := range ownedCollections {
			col, err := app.FindCollectionByNameOrId(name)
			if err != nil {
				return err
			}
			col.Fields.Add(&core.TextField{Name: "owner", Max: 30})
			col.AddIndex("idx_"+name+"_owner", false, "owner", "")
			col.ListRule, col.ViewRule = types.Pointer(deviceSees), types.Pointer(deviceSees)
			if name == "rides" {
				col.CreateRule, col.UpdateRule, col.DeleteRule = nil, nil, nil // tylko przez /api/hptm
			} else {
				col.CreateRule = types.Pointer(`@request.auth.collectionName = "devices"`)
				col.UpdateRule, col.DeleteRule = types.Pointer(deviceSees), types.Pointer(deviceSees)
			}
			if err := app.Save(col); err != nil {
				return err
			}
		}
		for _, name := range []string{"devices", "pairings"} {
			col, err := app.FindCollectionByNameOrId(name)
			if err != nil {
				return err
			}
			col.Fields.Add(&core.BoolField{Name: "trusted"})
			if err := app.Save(col); err != nil {
				return err
			}
		}
		_, err := app.DB().NewQuery("UPDATE devices SET trusted = TRUE").Execute()
		return err
	}, func(app core.App) error {
		authed := types.Pointer("@request.auth.id != ''")
		for _, name := range ownedCollections {
			col, err := app.FindCollectionByNameOrId(name)
			if err != nil {
				return err
			}
			col.Fields.RemoveByName("owner")
			col.RemoveIndex("idx_" + name + "_owner")
			col.ListRule, col.ViewRule = authed, authed
			if name != "rides" {
				col.CreateRule, col.UpdateRule, col.DeleteRule = authed, authed, authed
			}
			if err := app.Save(col); err != nil {
				return err
			}
		}
		for _, name := range []string{"devices", "pairings"} {
			col, err := app.FindCollectionByNameOrId(name)
			if err != nil {
				return err
			}
			col.Fields.RemoveByName("trusted")
			if err := app.Save(col); err != nil {
				return err
			}
		}
		return nil
	}, "6_owner_trusted.go")
}

var legacyProfiles = map[string]string{"spokojny": "calm", "normalny": "normal", "wariat": "crazy"}

var legacyClasses = map[string]string{"miasto": "city", "osiedle": "residential", "lokalna": "local",
	"krajowa": "national", "ekspresowa": "expressway", "autostrada": "motorway"}

func str(v any) string {
	s, _ := v.(string)
	return s

}
