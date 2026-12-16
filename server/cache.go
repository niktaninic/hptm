package main

import (
	"log"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"
)

// pbCache - cache of routes and geocoding in the "cache" collection.
type pbCache struct{ app core.App }

func (c pbCache) Get(key string, maxAge time.Duration) ([]byte, bool) {
	rec, err := c.app.FindFirstRecordByData("cache", "key", key)
	if err != nil {
		return nil, false
	}
	if time.Since(rec.GetDateTime("updated").Time()) > maxAge {
		return nil, false
	}
	raw, ok := rec.Get("data").(types.JSONRaw)
	return raw, ok && len(raw) > 0
}

func (c pbCache) Put(key, kind string, data []byte) {
	rec, err := c.app.FindFirstRecordByData("cache", "key", key)
	if err != nil {
		col, err := c.app.FindCollectionByNameOrId("cache")
		if err != nil {
			log.Println("cache:", err)
			return
		}
		rec = core.NewRecord(col)
		rec.Set("key", key)
	}
	rec.Set("kind", kind)
	rec.Set("data", types.JSONRaw(data))
	if err := c.app.Save(rec); err != nil {
		log.Println("cache:", err)
	}
}
