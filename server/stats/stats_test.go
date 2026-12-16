package stats

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRedactKeys(t *testing.T) {
	got := redact(`Get "https://api.tomtom.com/x.png?key=SEKRET&a=1": dial tcp: timeout`)
	if strings.Contains(got, "SEKRET") {
		t.Fatalf("klucz w błędzie: %s", got)
	}
}

func TestServiceNames(t *testing.T) {
	for u, want := range map[string]string{
		"https://api.tomtom.com/traffic/services/4/flowSegmentData/absolute/10/json": "tomtom",
		"https://api.tomtom.com/traffic/map/4/tile/flow/relative0/10/1/2.png":        "tomtom-tiles",
		"https://nominatim.openstreetmap.org/search":                                 "nominatim",
		"https://valhalla1.openstreetmap.de/route":                                   "valhalla",
		"https://overpass.private.coffee/api/interpreter":                            "overpass",
	} {
		pu, _ := url.Parse(u)
		if got := Service(pu); got != want {
			t.Errorf("%s → %s, a powinno %s", u, got, want)
		}
	}
}

func TestTransportCounts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			w.WriteHeader(502)
		}
		w.Write([]byte("hello"))
	}))
	defer srv.Close()
	c := Client(5 * time.Second)
	for _, p := range []string{"/ok?key=SEKRET", "/bad"} {
		resp, err := c.Get(srv.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	s := Get()
	host := strings.TrimPrefix(srv.URL, "http://")
	host = host[:strings.Index(host, ":")]
	c1 := s.Out[host]
	if c1.Requests != 2 || c1.Errors != 1 {
		t.Fatalf("liczniki: %+v", c1)
	}
	for _, call := range s.Recent {
		if strings.Contains(call.Path, "SEKRET") {
			t.Fatal("klucz w liście wywołań")
		}
	}
}
