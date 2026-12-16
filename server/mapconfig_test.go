package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMapConfig(t *testing.T) {
	m := &mapStore{dir: t.TempDir()}
	t.Setenv("MAP_DISABLE", "")
	if c := m.config(); c.Mode != "country" || c.Country != "PL" {
		t.Fatalf("no config should mean Poland like before, got %+v", c)
	}
	if r := m.config().region(); r != legacyPoland {
		t.Fatalf("Poland + margin: %s", r)
	}
	t.Setenv("MAP_DISABLE", "1")
	if c := m.config(); c.Mode != "off" {
		t.Fatalf("MAP_DISABLE without config = off, got %+v", c)
	}

	for _, bad := range []mapConfig{{Mode: "country", Country: "XX"}, {Mode: "bbox", BBox: "1,2,3"}, {Mode: "bbox", BBox: "10,50,5,55"}, {Mode: "whatever"}} {
		if err := bad.validate(); err == nil {
			t.Errorf("%+v should be rejected", bad)
		}
	}
	c := mapConfig{Mode: "country", Country: "de"}
	if err := c.validate(); err != nil || c.Country != "DE" {
		t.Fatalf("lowercase code: %v %+v", err, c)
	}
	if err := m.saveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got := m.config(); got != c {
		t.Fatalf("saved %+v, read %+v (saved config beats MAP_DISABLE)", c, got)
	}
	// a broken file falls back instead of crashing
	os.WriteFile(filepath.Join(m.dir, "config.json"), []byte("{"), 0o644)
	if got := m.config(); got.Mode != "off" {
		t.Fatalf("broken config: %+v", got)
	}
}

func TestLegacyVersionIsPoland(t *testing.T) {
	if r := (mapConfig{Mode: "country", Country: "DE"}).region(); r != "5.69,47.00,15.32,55.28" {
		t.Fatalf("Germany + margin: %s", r)
	}
	if (mapVersion{}).region() != legacyPoland {
		t.Fatal("version.json from older versions has no region - it was Poland")
	}
}

func TestFallbackStyle(t *testing.T) {
	tmpl := map[string]any{"glyphs": "http://x/map/assets/fonts/{fontstack}/{range}.pbf", "sprite": "http://x/map/assets/sprites/dark", "layers": []any{"lots"}}
	s := fallbackStyle(tmpl, "dark")
	if s["glyphs"] != tmpl["glyphs"] || s["sprite"] != tmpl["sprite"] {
		t.Fatal("fonts and icons must stay ours")
	}
	src := s["sources"].(map[string]any)["carto"].(map[string]any)
	if tiles := src["tiles"].([]string); len(tiles) != 4 || !strings.Contains(tiles[0], "dark_all") {
		t.Fatalf("dark map should be dark matter: %v", tiles)
	}
	if len(s["layers"].([]any)) != 2 {
		t.Fatal("background + raster only")
	}
}

func TestTr(t *testing.T) {
	r := func(h string) *http.Request {
		req, _ := http.NewRequest("GET", "/", nil)
		if h != "" {
			req.Header.Set("Accept-Language", h)
		}
		return req
	}
	for h, want := range map[string]string{"pl": "tak", "pl-PL,en;q=0.8": "tak", "en": "yes", "": "yes", "de-DE,pl;q=0.5": "yes"} {
		if got := tr(r(h), "tak", "yes"); got != want {
			t.Errorf("Accept-Language %q → %q, want %q", h, got, want)
		}
	}
}
