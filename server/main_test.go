package main

import (
	"net/http"
	"net/http/httptest"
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

func TestNetPolicy(t *testing.T) {
	p := newNetPolicy("10.8.0.0/24", "10.8.0.1", "10.0.20.10")
	req := func(peer, realIP string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/_/", nil)
		r.RemoteAddr = peer + ":5555"
		if realIP != "" {
			r.Header.Set("X-Real-IP", realIP)
			r.Header.Set("X-Forwarded-For", realIP)
		}
		p.sanitize(r)
		return r
	}
	cases := []struct {
		name         string
		peer, realIP string
		admin        bool
		ip           string
	}{
		{"z internetu podaje sobie 127.0.0.1", "203.0.113.7", "127.0.0.1", false, "203.0.113.7"},
		{"z internetu podaje sobie vpn", "203.0.113.7", "10.8.0.5", false, "203.0.113.7"},
		{"docker 172.x już nie wchodzi z automatu", "172.17.0.5", "", false, "172.17.0.5"},
		{"przez proxy z vpn", "10.0.20.10", "10.8.0.5", true, "10.8.0.5"},
		{"przez proxy z internetu", "10.0.20.10", "198.51.100.2", false, "198.51.100.2"},
		{"router z listy deny", "10.0.20.10", "10.8.0.1", false, "10.8.0.1"},
		{"prosto z vpn bez proxy", "10.8.0.7", "", true, "10.8.0.7"},
	}
	for _, c := range cases {
		r := req(c.peer, c.realIP)
		if got := p.adminAllowed(r); got != c.admin {
			t.Errorf("%s: /_/ = %v, chcę %v", c.name, got, c.admin)
		}
		if got := p.clientIP(r); got != c.ip {
			t.Errorf("%s: ip = %s, chcę %s", c.name, got, c.ip)
		}
		if c.peer != "10.0.20.10" && r.Header.Get("X-Forwarded-For") != "" {
			t.Errorf("%s: X-Forwarded-For od obcego powinien wylecieć", c.name)
		}
	}
}
