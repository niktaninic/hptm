package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"
	"github.com/pocketbase/pocketbase/tools/security"
	"github.com/pocketbase/pocketbase/tools/types"

	"hptm/server/routing"
)

// świeża baza z naszymi migracjami (pusty katalog → pocketbase sam się stawia)
func newApp(t *testing.T) *tests.TestApp {
	t.Helper()
	app, err := tests.NewTestApp(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bindOwnership(app)
	return app
}

func device(t *testing.T, app core.App, name string, trusted bool) (*core.Record, string) {
	t.Helper()
	col, err := app.FindCollectionByNameOrId("devices")
	if err != nil {
		t.Fatal(err)
	}
	d := core.NewRecord(col)
	d.SetEmail(strings.ToLower(name) + "@device.hptm.invalid")
	d.SetPassword(security.RandomString(30))
	d.Set("name", name)
	d.Set("trusted", trusted)
	if err := app.Save(d); err != nil {
		t.Fatal(err)
	}
	tok, err := d.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	return d, tok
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
func TestDeviceIsolation(t *testing.T) {
	cases := []struct {
		name, who, method, url, body string
		status                       int
		want, notWant                []string
	}{
		{"cudzy telefon widzi tylko swoje trasy", "a", "GET", "/api/collections/routes/records", "", 200,
			[]string{`"trasa-kumpla"`}, []string{`"trasa-innego"`, `"trasa-admina"`}},
		{"mój telefon widzi wszystko", "t", "GET", "/api/collections/routes/records", "", 200,
			[]string{`"trasa-kumpla"`, `"trasa-innego"`, `"trasa-admina"`}, nil},
		{"cudzy telefon nie skasuje cudzej trasy", "a", "DELETE", "/api/collections/routes/records/ROUTE_B", "", 404, nil, nil},
		{"cudzy telefon nie podszyje się pod właściciela", "a", "POST", "/api/collections/routes/records",
			`{"name":"podrzutek","owner":"OWNER_B","points":[{"name":"x","lat":52.2,"lon":21}]}`, 200, []string{`"owner":"OWNER_A"`}, nil},
		{"cudzy ślad gps niewidoczny w kolekcji", "a", "GET", "/api/collections/rides/records", "", 200, nil, []string{`"slad-innego"`}},
		{"cudzy ślad gps niewidoczny przez api", "a", "GET", "/api/hptm/rides/RIDE_B", "", 404, nil, nil},
		{"przebieg zlecony przez panel - telefon go dostaje", "a", "GET", "/api/hptm/rides/RIDE_CMD", "", 200, []string{`"samples"`}, nil},
		{"mój telefon dostaje cudzy ślad", "t", "GET", "/api/hptm/rides/RIDE_B", "", 200, []string{`"samples"`}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app := newApp(t)
			pts := `[{"name":"x","lat":52.2,"lon":21}]`
			a, ta := device(t, app, "kumpel", false)
			b, _ := device(t, app, "inny", false)
			_, tt := device(t, app, "moj", true)
			record(t, app, "routes", map[string]any{"name": "trasa-kumpla", "owner": a.Id, "points": pts})
			routeB := record(t, app, "routes", map[string]any{"name": "trasa-innego", "owner": b.Id, "points": pts})
			record(t, app, "routes", map[string]any{"name": "trasa-admina", "points": pts})
			rideB := record(t, app, "rides", map[string]any{"name": "slad-innego", "owner": b.Id, "recorded": true, "data": `{"samples":{"t":[0]}}`})
			rideCmd := record(t, app, "rides", map[string]any{"name": "zlecony", "data": `{"samples":{"t":[0]}}`})
			a.Set("ride", rideCmd.Id) // panel kazał kumplowi jechać „zlecony”
			if err := app.Save(a); err != nil {
				t.Fatal(err)
			}
			app.OnServe().BindFunc(func(se *core.ServeEvent) error {
				registerAPI(se, &routing.Router{}, "http://localhost")
				registerExtras(se)
				return se.Next()
			})
			r := strings.NewReplacer("ROUTE_B", routeB.Id, "RIDE_B", rideB.Id, "RIDE_CMD", rideCmd.Id, "OWNER_B", b.Id, "OWNER_A", a.Id)
			tok := map[string]string{"a": ta, "t": tt}[c.who]
			s := tests.ApiScenario{
				Name: c.name, Method: c.method, URL: r.Replace(c.url),
				Headers:        map[string]string{"Authorization": tok},
				ExpectedStatus: c.status, NotExpectedContent: c.notWant,
				TestAppFactory: func(testing.TB) *tests.TestApp { return app },
			}
			if c.body != "" {
				s.Body = strings.NewReader(r.Replace(c.body))
				s.Headers["Content-Type"] = "application/json"
			}
			for _, w := range c.want {
				s.ExpectedContent = append(s.ExpectedContent, r.Replace(w))
			}
			if c.status >= 400 {
				s.ExpectedContent = []string{`"data":{}`}
			}
			s.Test(t)
		})
	}
}

// bug 4 i 5: ADMIN_NETS bez doklejanych sieci, X-Real-IP tylko od zaufanego proxy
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
