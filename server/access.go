package main

import (
	"log"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

// who sees what.
//
// admin (panel) sees everything. a phone has a `trusted` flag:
//   - trusted ("my phone") sees and touches everything, like the panel - routes, profiles, rides
//   - not trusted (e.g. a mate's phone) only sees its own: routes and profiles it saved,
//     rides it computed or recorded, and whatever the panel just told it to drive
//
// the owner (`owner`) is always set by the server, a phone can't pass or swap it.

// deviceSees - pocketbase rule for collections with an owner field
const deviceSees = `@request.auth.collectionName = "devices" && (owner = @request.auth.id || @request.auth.trusted = true)`

// ownedCollections - collections with an owner (a phone can also create routes and presets)
var ownedCollections = []string{"routes", "presets", "rides"}

// bindOwnership - the server sets owner: on create = the phone, on update the old one stays.
func bindOwnership(app core.App) {
	for _, c := range []string{"routes", "presets"} {
		app.OnRecordCreateRequest(c).BindFunc(func(e *core.RecordRequestEvent) error {
			if e.Auth != nil && e.Auth.Collection().Name == "devices" {
				e.Record.Set("owner", e.Auth.Id)
			} else {
				e.Record.Set("owner", "") // admin - shared
			}
			return e.Next()
		})
		app.OnRecordUpdateRequest(c).BindFunc(func(e *core.RecordRequestEvent) error {
			e.Record.Set("owner", e.Record.Original().GetString("owner"))
			return e.Next()
		})
	}
}

// ownerOf - id of the phone making the request (empty = admin)
func ownerOf(e *core.RequestEvent) string {
	if isDevice(e) {
		return e.Auth.Id
	}
	return ""
}

// canSeeRide - whether the caller may get a ride (samples, stations, signs).
// phone: its own, trusted, or one the panel told it to drive now / at a set time.
func canSeeRide(e *core.RequestEvent, ride *core.Record) bool {
	if e.Auth == nil {
		return false
	}
	if e.Auth.IsSuperuser() {
		return true
	}
	if !isDevice(e) {
		return false
	}
	dev := e.Auth
	if dev.GetBool("trusted") || ride.GetString("owner") == dev.Id || dev.GetString("ride") == ride.Id {
		return true
	}
	var sch struct {
		Ride string `json:"ride"`
	}
	_ = dev.UnmarshalJSONField("scheduled", &sch)
	if sch.Ride == ride.Id {
		return true
	}
	// the "drive" command may have arrived before the phone reported the new ride
	var cmd struct {
		Ride string `json:"ride"`
	}
	_ = dev.UnmarshalJSONField("command", &cmd)
	return cmd.Ride == ride.Id
}

// ---- cleanup ----

// retention - how many days we keep. recorded drives (rides.recorded) never go, that's someone's real route.
var retention = []struct {
	table, column, extra string
	days                 int
}{
	{"cache", "updated", "", 90},
	{"rides", "created", " AND recorded = FALSE", 60},
	{"pairings", "created", "", 1},
}

func cleanup(app core.App) {
	for _, r := range retention {
		cutoff := types.NowDateTime().AddDate(0, 0, -r.days).String()
		q := "DELETE FROM " + r.table + " WHERE " + r.column + " < {:c}" + r.extra
		if _, err := app.DB().NewQuery(q).Bind(dbx.Params{"c": cutoff}).Execute(); err != nil {
			log.Println("cleanup", r.table, err)
		}
	}
}
