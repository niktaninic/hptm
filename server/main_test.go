package main

import (
	"testing"
	
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
	"github.com/pocketbase/pocketbase/tools/types"
)


// świeża baza z naszymi migracjami (pusty katalog → pocketbase sam się stawia)
func newApp(t *testing.T) *tests.TestApp {
	t.Helper()
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func record(t *testing.T, app core.App, collection string, data map[string]any) *core.Record {
	t.Helper()
	col, err := app.FindCollectionByNameOrId(collection)
	if err != nil {
		t.Fatal(err)
	}
	r := core.NewRecord(col)
	for k, v := range data {
		r.Set(k, v)
	}
	if err := app.Save(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func backdate(t *testing.T, app core.App, table, id string, days int) {
	t.Helper()
	when := types.NowDateTime().AddDate(0, 0, -days).String()
	if _, err := app.DB().NewQuery("UPDATE " + table + " SET created = {:w} WHERE id = {:id}").Bind(map[string]any{"w": when, "id": id}).Execute(); err != nil {
		t.Fatal(err)
	}
}

// bug 1: nocne sprzątanie wywalało nagrane jazdy razem ze starymi przebiegami
func TestCleanupKeepsRecordings(t *testing.T) {
	app := newApp(t)
	defer app.Cleanup()
	oldRide := record(t, app, "rides", map[string]any{"name": "stary przebieg"})
	oldRec := record(t, app, "rides", map[string]any{"name": "stare nagranie", "recorded": true})
	fresh := record(t, app, "rides", map[string]any{"name": "świeży"})
	backdate(t, app, "rides", oldRide.Id, 100)
	backdate(t, app, "rides", oldRec.Id, 400)

	cleanup(app)

	if _, err := app.FindRecordById("rides", oldRide.Id); err == nil {
		t.Error("stary przebieg powinien wylecieć")
	}
	if _, err := app.FindRecordById("rides", oldRec.Id); err != nil {
		t.Error("nagranie sprzed roku zniknęło")
	}
	if _, err := app.FindRecordById("rides", fresh.Id); err != nil {
		t.Error("świeży przebieg zniknął")
	}
}

// bug 3: cudzy telefon widział i kasował wszystko
