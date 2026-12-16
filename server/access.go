package main

import (
	"log"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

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
