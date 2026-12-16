package main

import (
	"log"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

// kto co widzi.
//
// admin (panel) widzi wszystko. telefon ma flagę `trusted`:
//   - trusted ("mój telefon") widzi i rusza wszystko, jak panel - trasy, profile, przebiegi
//   - nie-trusted (np. telefon kumpla) widzi tylko swoje: trasy i profile, które sam zapisał,
//     przebiegi, które sam policzył albo nagrał, i to, co panel kazał mu właśnie jechać
//
// właściciel (`owner`) jest zawsze ustawiany przez serwer, nie da się go podać ani podmienić z telefonu.

// deviceSees - reguła pocketbase dla kolekcji z polem owner
const deviceSees = `@request.auth.collectionName = "devices" && (owner = @request.auth.id || @request.auth.trusted = true)`

// ownedCollections - kolekcje z właścicielem (routes i presets telefon może też tworzyć)
var ownedCollections = []string{"routes", "presets", "rides"}

// bindOwnership - owner ustawia serwer: przy tworzeniu = telefon, przy edycji zostaje stary.
func bindOwnership(app core.App) {
	for _, c := range []string{"routes", "presets"} {
		app.OnRecordCreateRequest(c).BindFunc(func(e *core.RecordRequestEvent) error {
			if e.Auth != nil && e.Auth.Collection().Name == "devices" {
				e.Record.Set("owner", e.Auth.Id)
			} else {
				e.Record.Set("owner", "") // admin - wspólne
			}
			return e.Next()
		})
		app.OnRecordUpdateRequest(c).BindFunc(func(e *core.RecordRequestEvent) error {
			e.Record.Set("owner", e.Record.Original().GetString("owner"))
			return e.Next()
		})
	}
}

// ownerOf - id telefonu, który robi zapytanie (pusto = admin)
func ownerOf(e *core.RequestEvent) string {
	if isDevice(e) {
		return e.Auth.Id
	}
	return ""
}

// canSeeRide - czy ten, kto pyta, może dostać przebieg (próbki, stacje, znaki).
// telefon: swój, trusted, albo taki, który panel kazał mu jechać teraz / o godzinie.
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
	// polecenie „jedź” mogło już przyjść, a telefon jeszcze nie zgłosił nowego przebiegu
	var cmd struct {
		Ride string `json:"ride"`
	}
	_ = dev.UnmarshalJSONField("command", &cmd)
	return cmd.Ride == ride.Id
}

// ---- sprzątanie ----

// retention - ile dni trzymamy. nagrane jazdy (rides.recorded) nie wylatują nigdy, to czyjaś prawdziwa trasa.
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
			log.Println("sprzątanie", r.table, err)
		}
	}
}
