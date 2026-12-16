package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/security"
	"github.com/pocketbase/pocketbase/tools/types"

	"hptm/server/engine"
	"hptm/server/routing"
)

// rideRequest - POST /api/hptm/rides
type rideRequest struct {
	Points  []routing.Place         `json:"points"`
	Name    string                  `json:"name,omitempty"`
	Profile string                  `json:"profile,omitempty"`
	Classes map[string]engine.Range `json:"classes,omitempty"`
	// loop - drives again after arriving (route closed back to the start).
	Loop bool `json:"loop,omitempty"`
	// RoundTrip - there and back on the same road.
	RoundTrip bool   `json:"round_trip,omitempty"`
	Source    string `json:"source,omitempty"` // "", "graphhopper", "valhalla"
	Seed      uint64 `json:"seed,omitempty"`
	// departure - when it starts (RFC 3339); empty = now. traffic depends on it.
	Departure string `json:"departure,omitempty"`
	// signals - lights clicked on the map (always red n s / always green), GreenWave - green wave
	Signals   []engine.SignalRule `json:"signals,omitempty"`
	GreenWave bool                `json:"green_wave,omitempty"`
}

const codeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // no 0/O and 1/I

// limits how many rides are computed at once (small container)
var computing = make(chan struct{}, 2)

func isDevice(e *core.RequestEvent) bool {
	return e.Auth != nil && e.Auth.Collection().Name == "devices"
}

func registerAPI(se *core.ServeEvent, router *routing.Router, baseURL string) {
	g := se.Router.Group("/api/hptm")

	// driving profiles (for the sliders)
	g.GET("/profiles", func(e *core.RequestEvent) error {
		return e.JSON(http.StatusOK, map[string]any{"profiles": engine.Profiles, "classes": engine.DriveClasses,
			"features": map[string]bool{"traffic": router.TomTom.Key != "", "fuel": router.Overpass != nil, "poi": router.Overpass != nil, "notify": ntfyURL != ""}})
	}).Bind(apis.RequireAuth())

	// place search (Nominatim with a cache) or "lat, lon"
	g.GET("/search", func(e *core.RequestEvent) error {
		res, err := router.Search(e.Request.Context(), e.Request.URL.Query().Get("q"))
		if err != nil {
			return e.BadRequestError(tr(e.Request, "nie udało się wyszukać: ", "search failed: ")+err.Error(), nil)
		}
		return e.JSON(http.StatusOK, map[string]any{"results": res})
	}).Bind(apis.RequireAuth())

	// place name for a point from the map (long press in the panel)
	g.GET("/reverse", func(e *core.RequestEvent) error {
		q := e.Request.URL.Query()
		lat, e1 := strconv.ParseFloat(q.Get("lat"), 64)
		lon, e2 := strconv.ParseFloat(q.Get("lon"), 64)
		if e1 != nil || e2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
			return e.BadRequestError(tr(e.Request, "złe współrzędne", "bad coordinates"), nil)
		}
		return e.JSON(http.StatusOK, router.Reverse(e.Request.Context(), lat, lon))
	}).Bind(apis.RequireAuth())

	// traffic on the map (TomTom tiles through us - the key stays on the server)
	se.Router.GET("/map/traffic/{z}/{x}/{y}", func(e *core.RequestEvent) error {
		z, e1 := strconv.Atoi(e.Request.PathValue("z"))
		x, e2 := strconv.Atoi(e.Request.PathValue("x"))
		y, e3 := strconv.Atoi(strings.TrimSuffix(e.Request.PathValue("y"), ".png"))
		if e1 != nil || e2 != nil || e3 != nil || z < 4 || z > 20 || x < 0 || y < 0 || x >= 1<<z || y >= 1<<z {
			return e.BadRequestError(tr(e.Request, "zły kafelek", "bad tile"), nil)
		}
		png, err := router.TomTom.TrafficTile(e.Request.Context(), z, x, y, e.Request.URL.Query().Get("dark") == "1")
		if err != nil {
			if errors.Is(err, routing.ErrTileLimit) {
				return e.NoContent(http.StatusNoContent)
			}
			if errors.Is(err, routing.ErrTilesDown) {
				return e.Error(http.StatusServiceUnavailable, err.Error(), nil)
			}
			return e.Error(http.StatusBadGateway, err.Error(), nil)
		}
		e.Response.Header().Set("Cache-Control", "private, max-age=120")
		return e.Blob(http.StatusOK, "image/png", png)
	}).Bind(apis.RequireAuth())

	// route + drive simulation → a saved ride
	g.POST("/rides", func(e *core.RequestEvent) error {
		var req rideRequest
		if err := e.BindBody(&req); err != nil {
			return e.BadRequestError(tr(e.Request, "złe zlecenie", "bad request"), err)
		}
		if len(req.Signals) > 300 {
			return e.BadRequestError(tr(e.Request, "za dużo ręcznie ustawionych świateł (max 300)", "too many lights set by hand (max 300)"), nil)
		}
		if len(req.Points) < 2 || len(req.Points) > 25 {
			return e.BadRequestError(tr(e.Request, "potrzeba od 2 do 25 punktów", "needs 2 to 25 points"), nil)
		}
		profile, err := engine.ProfileByName(req.Profile, req.Classes)
		if err != nil {
			return e.BadRequestError(err.Error(), nil)
		}
		pts := make([]engine.Point, 0, len(req.Points)*2)
		for _, p := range req.Points {
			pts = append(pts, engine.Point{Lat: p.Lat, Lon: p.Lon})
		}
		if req.RoundTrip {
			for i := len(req.Points) - 2; i >= 0; i-- {
				pts = append(pts, engine.Point{Lat: req.Points[i].Lat, Lon: req.Points[i].Lon})
			}
		} else if req.Loop && engine.Distance(pts[0], pts[len(pts)-1]) > 50 {
			pts = append(pts, pts[0]) // the loop closes back to the start
		}
		if req.Name == "" {
			req.Name = routeName(req, tr(e.Request, "pl", "en") == "pl")
		}
		if req.Seed == 0 {
			req.Seed = rand.Uint64()
		}
		departure := time.Now()
		if req.Departure != "" {
			d, err := time.Parse(time.RFC3339, req.Departure)
			if err != nil {
				return e.BadRequestError(tr(e.Request, "zła godzina startu", "bad start time"), nil)
			}
			departure = d
		}
		req.Departure = departure.UTC().Format(time.RFC3339)

		select {
		case computing <- struct{}{}:
			defer func() { <-computing }()
		case <-e.Request.Context().Done():
			return e.Request.Context().Err()
		}

		rt, err := router.Route(e.Request.Context(), pts, req.Source)
		if err != nil {
			return e.Error(http.StatusBadGateway, err.Error(), nil)
		}
		id := security.RandomStringWithAlphabet(15, "abcdefghijklmnopqrstuvwxyz0123456789")
		live := router.LiveFlow(e.Request.Context(), rt, departure)
		var stops []engine.Stop
		for _, p := range req.Points[1 : len(req.Points)-1] {
			if p.StopS > 0 {
				stops = append(stops, engine.Stop{Lat: p.Lat, Lon: p.Lon, DurationS: math.Min(p.StopS, 12*3600)})
			}
		}
		res, err := engine.Simulate(rt, engine.Options{ID: id, Name: req.Name, Profile: profile, Seed: req.Seed, Loop: req.Loop, Departure: departure, Live: live, Stops: stops,
			Signals: req.Signals, GreenWave: req.GreenWave})
		if err != nil {
			return e.BadRequestError(err.Error(), nil)
		}

		col, err := e.App.FindCollectionByNameOrId("rides")
		if err != nil {
			return err
		}
		rec := core.NewRecord(col)
		rec.Id = id
		rec.Set("name", req.Name)
		rec.Set("owner", ownerOf(e))
		rec.Set("request", req)
		rec.Set("summary", res.Summary)
		rec.Set("line", res.Line)
		speed := speedProfile(res.Ride)
		rec.Set("speed", speed)
		data, _ := json.Marshal(res.Ride)
		rec.Set("data", types.JSONRaw(data))
		if err := e.App.Save(rec); err != nil {
			return err
		}
		// signs along the route are computed in the background (Overpass can be slow) - by the time the panel asks, they're often cached
		go func(line [][2]float64) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, _ = router.POIAlong(ctx, id, line)
		}(res.Line)
		return e.JSON(http.StatusOK, map[string]any{
			"id": id, "name": req.Name, "summary": res.Summary, "line": res.Line, "segments": res.Ride.Segments,
			"departure": req.Departure, "live": len(live) > 0, "speed": speed,
		})
	}).Bind(apis.RequireAuth(), apis.BodyLimit(1<<20))

	// the full ride (samples) to play on the phone
	g.GET("/rides/{id}", func(e *core.RequestEvent) error {
		rec, err := e.App.FindRecordById("rides", e.Request.PathValue("id"))
		if err != nil {
			return e.NotFoundError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil)
		}
		if !canSeeRide(e, rec) {
			return e.NotFoundError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil) // someone else's - pretend it doesn't exist
		}
		raw, _ := rec.Get("data").(types.JSONRaw)
		e.Response.Header().Set("Cache-Control", "private, max-age=86400")
		return e.Blob(http.StatusOK, "application/json", raw)
	}).Bind(apis.RequireAuth()) // gzip is done by the web layer (web.go)

	// fuel stations along a computed ride (stop editor in the panel)
	g.GET("/rides/{id}/fuel", func(e *core.RequestEvent) error {
		rec, err := e.App.FindRecordById("rides", e.Request.PathValue("id"))
		if err != nil {
			return e.NotFoundError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil)
		}
		if !canSeeRide(e, rec) {
			return e.NotFoundError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil) // someone else's - pretend it doesn't exist
		}
		var line [][2]float64
		if err := rec.UnmarshalJSONField("line", &line); err != nil || len(line) < 2 {
			return e.BadRequestError(tr(e.Request, "przebieg bez linii", "ride has no line"), nil)
		}
		st, err := router.FuelAlong(e.Request.Context(), rec.Id, line)
		if err != nil {
			return e.Error(http.StatusBadGateway, tr(e.Request, "nie udało się pobrać stacji: ", "couldn't fetch stations: ")+err.Error(), nil)
		}
		return e.JSON(http.StatusOK, map[string]any{"stations": st})
	}).Bind(apis.RequireAuth())

	// lights, STOP, crossings, rail crossings and speed cameras along a ride (map in the panel and the app)
	g.GET("/rides/{id}/poi", func(e *core.RequestEvent) error {
		rec, err := e.App.FindRecordById("rides", e.Request.PathValue("id"))
		if err != nil {
			return e.NotFoundError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil)
		}
		if !canSeeRide(e, rec) {
			return e.NotFoundError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil) // someone else's - pretend it doesn't exist
		}
		var line [][2]float64
		if err := rec.UnmarshalJSONField("line", &line); err != nil || len(line) < 2 {
			return e.BadRequestError(tr(e.Request, "przebieg bez linii", "ride has no line"), nil)
		}
		p, err := router.POIAlong(e.Request.Context(), rec.Id, line)
		if err != nil {
			return e.Error(http.StatusBadGateway, tr(e.Request, "nie udało się pobrać znaków: ", "couldn't fetch signs: ")+err.Error(), nil)
		}
		counts := map[string]int{}
		for _, x := range p {
			counts[x.Kind]++
		}
		e.Response.Header().Set("Cache-Control", "private, max-age=86400")
		return e.JSON(http.StatusOK, map[string]any{"poi": p, "counts": counts})
	}).Bind(apis.RequireAuth())

	// panel: a new pairing code (QR) - valid for 10 minutes, single use
	g.POST("/pairing", func(e *core.RequestEvent) error {
		// trusted: "my phone" (sees everything) or someone else's (only its own). no body = someone else's, safer
		var b struct {
			Trusted bool `json:"trusted"`
		}
		_ = e.BindBody(&b)
		col, err := e.App.FindCollectionByNameOrId("pairings")
		if err != nil {
			return err
		}
		code := security.RandomStringWithAlphabet(8, codeAlphabet)
		expires := types.NowDateTime().Add(10 * time.Minute)
		rec := core.NewRecord(col)
		rec.Set("code", code)
		rec.Set("expires", expires)
		rec.Set("trusted", b.Trusted)
		if err := e.App.Save(rec); err != nil {
			return err
		}
		link := "hptm://pair?s=" + url.QueryEscape(baseURL) + "&c=" + code
		return e.JSON(http.StatusOK, map[string]any{"code": code, "expires": expires, "link": link})
	}).Bind(apis.RequireSuperuserAuth())

	// phone: code from the QR → device account + token
	g.POST("/pair", func(e *core.RequestEvent) error {
		var b struct {
			Code  string `json:"code"`
			Name  string `json:"name"`
			Model string `json:"model"`
		}
		if err := e.BindBody(&b); err != nil {
			return e.BadRequestError(tr(e.Request, "złe dane", "bad data"), err)
		}
		code := strings.ToUpper(strings.TrimSpace(b.Code))
		var dev *core.Record
		err := e.App.RunInTransaction(func(tx core.App) error {
			p, err := tx.FindFirstRecordByData("pairings", "code", code)
			if err != nil || p.GetBool("used") || p.GetDateTime("expires").Time().Before(time.Now()) {
				return fmt.Errorf("invalid code")
			}
			p.Set("used", true)
			if err := tx.Save(p); err != nil {
				return err
			}
			col, err := tx.FindCollectionByNameOrId("devices")
			if err != nil {
				return err
			}
			dev = core.NewRecord(col)
			dev.SetEmail(strings.ToLower(security.RandomStringWithAlphabet(16, "abcdefghijklmnopqrstuvwxyz0123456789")) + "@device.hptm.invalid")
			dev.SetPassword(security.RandomString(40))
			name := strings.TrimSpace(b.Name)
			if name == "" {
				name = b.Model
			}
			dev.Set("name", truncate(name, 80))
			dev.Set("model", truncate(b.Model, 120))
			dev.Set("state", "new")
			dev.Set("trusted", p.GetBool("trusted"))
			dev.Set("last_seen", types.NowDateTime())
			return tx.Save(dev)
		})
		if err != nil {
			return e.BadRequestError(tr(e.Request, "kod nieważny albo już użyty - wygeneruj nowy w panelu", "code invalid or already used - make a new one in the panel"), nil)
		}
		return apis.RecordAuthResponse(e, dev, "code", nil)
	}).Bind(apis.BodyLimit(4096))

	// phone: state and position (every few seconds) → the panel sees it via realtime
	g.POST("/state", func(e *core.RequestEvent) error {
		if !isDevice(e) {
			return e.ForbiddenError(tr(e.Request, "tylko dla urządzeń", "devices only"), nil)
		}
		var b struct {
			State    string          `json:"state"`
			Ride     string          `json:"ride"`
			Position json.RawMessage `json:"position"`
		}
		if err := e.BindBody(&b); err != nil {
			return e.BadRequestError(tr(e.Request, "złe dane", "bad data"), err)
		}
		rec, err := e.App.FindRecordById("devices", e.Auth.Id)
		if err != nil {
			return e.NotFoundError("", nil)
		}
		rec.Set("state", truncate(b.State, 20))
		rec.Set("ride", truncate(b.Ride, 30))
		if len(b.Position) > 0 {
			rec.Set("position", types.JSONRaw(b.Position))
		}
		rec.Set("last_seen", types.NowDateTime())
		if err := e.App.Save(rec); err != nil {
			return err
		}
		return e.NoContent(http.StatusNoContent)
	}).Bind(apis.RequireAuth("devices"), apis.BodyLimit(4096))

	// panel: a command for a phone (drive / pause / resume / rate / stop)
	g.POST("/devices/{id}/command", func(e *core.RequestEvent) error {
		var b struct {
			Action string  `json:"action"`
			Ride   string  `json:"ride,omitempty"`
			Rate   float64 `json:"rate,omitempty"`
			FromS  float64 `json:"from_s,omitempty"`
		}
		if err := e.BindBody(&b); err != nil {
			return e.BadRequestError(tr(e.Request, "złe dane", "bad data"), err)
		}
		switch b.Action {
		case "drive":
			if _, err := e.App.FindRecordById("rides", b.Ride); err != nil {
				return e.BadRequestError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil)
			}
		case "pause", "resume", "stop":
		case "rate":
			if b.Rate <= 0 || b.Rate > 100 {
				return e.BadRequestError(tr(e.Request, "tempo 0-100", "rate 0-100"), nil)
			}
		default:
			return e.BadRequestError(tr(e.Request, "nieznana akcja", "unknown action"), nil)
		}
		rec, err := e.App.FindRecordById("devices", e.Request.PathValue("id"))
		if err != nil {
			return e.NotFoundError(tr(e.Request, "nie ma takiego urządzenia", "no such device"), nil)
		}
		cmd := map[string]any{"seq": time.Now().UnixMilli(), "action": b.Action, "ride": b.Ride, "rate": b.Rate, "from_s": b.FromS}
		rec.Set("command", cmd)
		if err := e.App.Save(rec); err != nil {
			return err
		}
		return e.JSON(http.StatusOK, cmd)
	}).Bind(apis.RequireSuperuserAuth())

	// panel: schedule a start at a time (the server sends "drive", the phone doesn't have to remember anything)
	g.POST("/devices/{id}/schedule", func(e *core.RequestEvent) error {
		if !e.HasSuperuserAuth() && !(isDevice(e) && e.Auth.Id == e.Request.PathValue("id")) {
			return e.ForbiddenError(tr(e.Request, "tylko panel albo ten telefon", "only the panel or this phone"), nil)
		}
		var b struct {
			Ride string  `json:"ride"`
			At   string  `json:"at"`
			Rate float64 `json:"rate,omitempty"`
		}
		if err := e.BindBody(&b); err != nil {
			return e.BadRequestError(tr(e.Request, "złe dane", "bad data"), err)
		}
		at, err := time.Parse(time.RFC3339, b.At)
		if err != nil || at.Before(time.Now().Add(-time.Minute)) || at.After(time.Now().Add(8*24*time.Hour)) {
			return e.BadRequestError(tr(e.Request, "godzina startu: od teraz do tygodnia naprzód", "start time: from now up to a week ahead"), nil)
		}
		if r, err := e.App.FindRecordById("rides", b.Ride); err != nil || !canSeeRide(e, r) {
			return e.BadRequestError(tr(e.Request, "nie ma takiego przebiegu", "no such ride"), nil)
		}
		if b.Rate < 0 || b.Rate > 100 {
			return e.BadRequestError(tr(e.Request, "tempo 0-100", "rate 0-100"), nil)
		}
		rec, err := e.App.FindRecordById("devices", e.Request.PathValue("id"))
		if err != nil {
			return e.NotFoundError(tr(e.Request, "nie ma takiego urządzenia", "no such device"), nil)
		}
		sch := map[string]any{"ride": b.Ride, "at": at.UTC().Format(time.RFC3339), "rate": b.Rate}
		rec.Set("scheduled", sch)
		if err := e.App.Save(rec); err != nil {
			return err
		}
		return e.JSON(http.StatusOK, sch)
	}).Bind(apis.RequireAuth())

	g.DELETE("/devices/{id}/schedule", func(e *core.RequestEvent) error {
		if !e.HasSuperuserAuth() && !(isDevice(e) && e.Auth.Id == e.Request.PathValue("id")) {
			return e.ForbiddenError(tr(e.Request, "tylko panel albo ten telefon", "only the panel or this phone"), nil)
		}
		rec, err := e.App.FindRecordById("devices", e.Request.PathValue("id"))
		if err != nil {
			return e.NotFoundError(tr(e.Request, "nie ma takiego urządzenia", "no such device"), nil)
		}
		rec.Set("scheduled", nil)
		if err := e.App.Save(rec); err != nil {
			return err
		}
		return e.NoContent(http.StatusNoContent)
	}).Bind(apis.RequireAuth())
}

// runSchedules - every few seconds: scheduled starts whose time has come → a "drive" command.
// if the server was down at start time, the phone starts from where it would already be (from_s).
func runSchedules(app core.App) {
	recs, err := app.FindRecordsByFilter("devices", "scheduled != null && scheduled != ''", "", 0, 0)
	if err != nil {
		return
	}
	for _, rec := range recs {
		var sch struct {
			Ride string  `json:"ride"`
			At   string  `json:"at"`
			Rate float64 `json:"rate"`
		}
		if err := rec.UnmarshalJSONField("scheduled", &sch); err != nil || sch.Ride == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339, sch.At)
		if err != nil || time.Now().Before(at) {
			continue
		}
		cmd := map[string]any{"seq": time.Now().UnixMilli(), "action": "drive", "ride": sch.Ride, "rate": sch.Rate,
			"from_s": math.Floor(time.Since(at).Seconds())}
		if time.Since(at) < 10*time.Second {
			cmd["from_s"] = 0.0
		}
		rec.Set("command", cmd)
		rec.Set("scheduled", nil)
		if err := app.Save(rec); err != nil {
			log.Println("scheduled start:", err)
		}
	}
}

func routeName(r rideRequest, polish bool) string {
	n := func(p routing.Place) string {
		if p.Name != "" {
			return p.Name
		}
		return fmt.Sprintf("%.4f, %.4f", p.Lat, p.Lon)
	}
	s := n(r.Points[0]) + " → " + n(r.Points[len(r.Points)-1])
	if r.RoundTrip {
		s += map[bool]string{true: " i z powrotem", false: " and back"}[polish]
	} else if r.Loop {
		s += map[bool]string{true: " (pętla)", false: " (loop)"}[polish]
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
