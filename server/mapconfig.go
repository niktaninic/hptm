package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// which map the server keeps locally: nothing (clients fall back to CARTO raster tiles), a country, or a custom box.
// lives in the data volume next to the map, so the panel can change it without touching .env.

//go:embed countries.json
var countriesJSON []byte

// country bounding boxes: ISO 3166-1 alpha-2 → name + [minLon, minLat, maxLon, maxLat]
// (sandstrom/country-bounding-boxes, Unlicense, from Natural Earth)
type country struct {
	Name string     `json:"name"`
	BBox [4]float64 `json:"bbox"`
}

var countries = func() map[string]country {
	var c map[string]country
	if err := json.Unmarshal(countriesJSON, &c); err != nil {
		panic(err)
	}
	return c
}()

// margin around a country so roads just across the border still render (~30 km)
const bboxMargin = 0.3

type mapConfig struct {
	Mode    string `json:"mode"`              // off | country | bbox
	Country string `json:"country,omitempty"` // ISO-2, for mode=country
	BBox    string `json:"bbox,omitempty"`    // minLon,minLat,maxLon,maxLat, for mode=bbox
}

func (m *mapStore) configFile() string { return filepath.Join(m.dir, "config.json") }

// config - saved choice; without one: Poland (what older versions always did), or off when MAP_DISABLE is set
func (m *mapStore) config() mapConfig {
	var c mapConfig
	if b, err := os.ReadFile(m.configFile()); err == nil && json.Unmarshal(b, &c) == nil && c.validate() == nil {
		return c
	}
	if os.Getenv("MAP_DISABLE") != "" {
		return mapConfig{Mode: "off"}
	}
	return mapConfig{Mode: "country", Country: "PL"}
}

func (m *mapStore) saveConfig(c mapConfig) error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	b, _ := json.Marshal(c)
	return os.WriteFile(m.configFile(), b, 0o644)
}

func (c *mapConfig) validate() error {
	switch c.Mode {
	case "off":
		c.Country, c.BBox = "", ""
		return nil
	case "country":
		c.Country = strings.ToUpper(c.Country)
		if _, ok := countries[c.Country]; !ok {
			return fmt.Errorf("unknown country %q", c.Country)
		}
		c.BBox = ""
		return nil
	case "bbox":
		if _, err := parseBBox(c.BBox); err != nil {
			return err
		}
		c.Country = ""
		return nil
	}
	return fmt.Errorf("unknown map mode %q", c.Mode)
}

// region - what goes to pmtiles extract and into version.json (so a changed choice means a new download)
func (c mapConfig) region() string {
	switch c.Mode {
	case "country":
		if c.Country == "PL" {
			return legacyPoland // exactly what older versions downloaded - upgrading must not re-fetch 4.6 GB
		}
		b := countries[c.Country].BBox
		return fmt.Sprintf("%.2f,%.2f,%.2f,%.2f", max(b[0]-bboxMargin, -180), max(b[1]-bboxMargin, -85), min(b[2]+bboxMargin, 180), min(b[3]+bboxMargin, 85))
	case "bbox":
		return c.BBox
	}
	return ""
}

func parseBBox(s string) ([4]float64, error) {
	var b [4]float64
	p := strings.Split(s, ",")
	if len(p) != 4 {
		return b, fmt.Errorf("bbox needs 4 numbers: minLon,minLat,maxLon,maxLat")
	}
	for i, x := range p {
		v, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return b, fmt.Errorf("bbox: %q is not a number", x)
		}
		b[i] = v
	}
	if b[0] < -180 || b[2] > 180 || b[1] < -85 || b[3] > 85 || b[0] >= b[2] || b[1] >= b[3] {
		return b, fmt.Errorf("bbox out of range or upside down")
	}
	return b, nil
}
