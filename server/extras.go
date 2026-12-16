package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/security"
	"github.com/pocketbase/pocketbase/tools/types"

	"hptm/server/engine"
	"hptm/server/stats"
)

// speedProfile - chart for the panel: [km, km/h, limit] every bit (max ~600 points, limit 0 = unknown).
func speedProfile(r engine.Ride) [][3]float64 {
	s := r.Samples
	n := len(s.T)
	if n < 2 {
		return nil
	}
	every := max(1, n/600)
	out := make([][3]float64, 0, n/every+2)
	dist, seg := 0.0, 0
	for i := 0; i < n; i++ {
		if i > 0 {
			dist += engine.Distance(engine.Point{Lat: s.Lat[i-1], Lon: s.Lon[i-1]}, engine.Point{Lat: s.Lat[i], Lon: s.Lon[i]})
		}
		for seg+1 < len(r.Segments) && r.Segments[seg+1].From <= s.T[i] {
			seg++
		}
		if i%every != 0 && i != n-1 {
			continue
		}
		limit := 0.0
		if seg < len(r.Segments) && r.Segments[seg].Limit != nil {
			limit = float64(*r.Segments[seg].Limit)
		}
		out = append(out, [3]float64{math.Round(dist/10) / 100, math.Round(s.V[i] * 3.6), limit})
	}
	return out
}

// recordedSamples - what the app recorded with real GPS (columns like in a ride).
type recordedRide struct {
	// ID - picked by the phone (15 chars a-z0-9), so a retried upload after a dropped connection doesn't duplicate
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Samples engine.Samples `json:"samples"`
}

func registerExtras(se *core.ServeEvent) {
	g := se.Router.Group("/api/hptm")

	// a drive recorded by a phone → a regular ride that can later be played back on any phone
	g.POST("/rides/recorded", func(e *core.RequestEvent) error {
		var in recordedRide
		if err := e.BindBody(&in); err != nil {
			return e.BadRequestError(tr(e.Request, "zły format nagrania", "bad recording format"), err)
		}
		s := in.Samples
		n := len(s.T)
		if n < 10 || len(s.Lat) != n || len(s.Lon) != n || len(s.V) != n || len(s.Heading) != n || len(s.Accuracy) != n || len(s.Alt) != n {
			return e.BadRequestError(tr(e.Request, "za krótkie albo krzywe nagranie", "recording too short or malformed"), nil)
		}
		t0 := s.T[0]
		for i := range s.T {
			s.T[i] -= t0
			if i > 0 && s.T[i] <= s.T[i-1] {
				return e.BadRequestError(tr(e.Request, "czas w nagraniu musi rosnąć", "time in the recording must increase"), nil)
			}
		}
		if s.T[n-1] > 24*3600 {
			return e.BadRequestError(tr(e.Request, "nagranie dłuższe niż doba", "recording longer than a day"), nil)
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = tr(e.Request, "nagranie ", "recording ") + time.Now().In(warsaw()).Format("02.01 15:04")
		}
		id := in.ID
		if !validID(id) {
			id = security.RandomStringWithAlphabet(15, "abcdefghijklmnopqrstuvwxyz0123456789")
		} else if old, err := e.App.FindRecordById("rides", id); err == nil {
			// same recording a second time (the phone didn't get the response) - hand back what's already there
			if !canSeeRide(e, old) {
				return e.BadRequestError(tr(e.Request, "zajęte id nagrania", "recording id already taken"), nil)
			}
			var sum engine.Summary
			_ = old.UnmarshalJSONField("summary", &sum)
			return e.JSON(http.StatusOK, map[string]any{"id": old.Id, "name": old.GetString("name"), "summary": sum, "duplicate": true})
		}
		ride := engine.Ride{Version: 1, ID: id, Name: name, Samples: s}

		// summary and the line for the map
		dist, vmax, stops, still := 0.0, 0.0, 0, 0.0
		line := [][2]float64{{s.Lat[0], s.Lon[0]}}
		every := max(1, n/1500)
		for i := 1; i < n; i++ {
			dist += engine.Distance(engine.Point{Lat: s.Lat[i-1], Lon: s.Lon[i-1]}, engine.Point{Lat: s.Lat[i], Lon: s.Lon[i]})
			vmax = math.Max(vmax, s.V[i])
			if s.V[i] < 0.5 {
				still += s.T[i] - s.T[i-1]
				if still >= 3 && still-(s.T[i]-s.T[i-1]) < 3 {
					stops++ // a stop counts once, when it stands still longer than 3 s
				}
			} else {
				still = 0
			}
			if i%every == 0 || i == n-1 {
				line = append(line, [2]float64{s.Lat[i], s.Lon[i]})
			}
		}
		dur := s.T[n-1]
		sum := engine.Summary{LengthM: math.Round(dist), DurationS: dur, VmaxKmh: math.Round(vmax * 3.6), Stops: stops, Source: "nagranie"}
		if dur > 0 {
			sum.AvgKmh = math.Round(dist / dur * 3.6)
		}

		col, err := e.App.FindCollectionByNameOrId("rides")
		if err != nil {
			return err
		}
		rec := core.NewRecord(col)
		rec.Id = id
		rec.Set("name", name)
		rec.Set("owner", ownerOf(e))
		rec.Set("request", map[string]any{"recorded": true})
		rec.Set("summary", sum)
		rec.Set("line", line)
		rec.Set("speed", speedProfile(ride))
		rec.Set("recorded", true)
		data, _ := json.Marshal(ride)
		rec.Set("data", types.JSONRaw(data))
		if err := e.App.Save(rec); err != nil {
			return err
		}
		return e.JSON(http.StatusOK, map[string]any{"id": id, "name": name, "summary": sum, "line": line})
	}).Bind(apis.RequireAuth(), apis.BodyLimit(32<<20))
}

func validID(id string) bool {
	if len(id) != 15 {
		return false
	}
	for _, c := range id {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return false
		}
	}
	return true
}

func warsaw() *time.Location {
	if l, err := time.LoadLocation("Europe/Warsaw"); err == nil {
		return l
	}
	return time.Local
}

// ---- notifications: arrived / stopped / error ----

// NTFY_URL - e.g. https://ntfy.sh/your-secret-topic (or your own ntfy). empty = nothing gets sent.
var ntfyURL = strings.TrimSpace(os.Getenv("NTFY_URL"))

// watchDevices - a phone going from driving to arrived/stopped/error → notification (ntfy).
// the panel in a browser does its own notifications from realtime, this one's for the phone when the panel is closed.
func watchDevices(app core.App) {
	if ntfyURL == "" {
		return
	}
	app.OnRecordAfterUpdateSuccess("devices").BindFunc(func(e *core.RecordEvent) error {
		was, now := e.Record.Original().GetString("state"), e.Record.GetString("state")
		if was == now || (was != "driving" && was != "paused") {
			return e.Next()
		}
		name := e.Record.GetString("name")
		var msg string
		switch now {
		case "arrived":
			msg = name + trNtfy(" dojechał 🏁", " arrived 🏁")
		case "stopped", "waiting":
			msg = name + trNtfy(" zatrzymany", " stopped")
		case "error":
			msg = name + trNtfy(" - błąd jazdy, zajrzyj do panelu", " - drive error, check the panel")
		default:
			return e.Next()
		}
		go notify(msg)
		return e.Next()
	})
}

func notify(msg string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ntfyURL, strings.NewReader(msg))
	if err != nil {
		return
	}
	req.Header.Set("Title", "hptm")
	req.Header.Set("Tags", "car")
	resp, err := stats.Client(15 * time.Second).Do(req)
	if err != nil {
		log.Println("ntfy:", err)
		return
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		log.Println("ntfy:", fmt.Sprint(resp.StatusCode))
	}
}
