// package stats - liczniki dla panelu deweloperskiego: wywołania zewnętrznych API (TomTom, Nominatim, Valhalla...),
// trafienia w pamięć podręczną i zapytania przychodzące. W pamięci od startu + dzienne sumy (zapisywane przez main).
// nigdy nie zapisujemy query stringów - tam bywają klucze API.
package stats

import (
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// call - jedno wywołanie (do listy ostatnich).
type Call struct {
	Time    time.Time `json:"time"`
	Service string    `json:"service"`
	Method  string    `json:"method"`
	Path    string    `json:"path"`
	Status  int       `json:"status"`
	Ms      int64     `json:"ms"`
	Bytes   int64     `json:"bytes"`
	Err     string    `json:"err,omitempty"`
}

// counter - sumy dla jednej usługi albo ścieżki.
type Counter struct {
	Requests int64     `json:"requests"`
	Errors   int64     `json:"errors"`
	Cached   int64     `json:"cached"`
	Ms       int64     `json:"ms"`
	MaxMs    int64     `json:"max_ms"`
	Bytes    int64     `json:"bytes"`
	Last     time.Time `json:"last"`
	LastErr  string    `json:"last_err,omitempty"`
}

func (c *Counter) add(ms, bytes int64, failed bool, errText string, now time.Time) {
	c.Requests++
	c.Ms += ms
	c.MaxMs = max(c.MaxMs, ms)
	c.Bytes += bytes
	c.Last = now
	if failed {
		c.Errors++
		c.LastErr = errText
	}
}

const recentMax = 300

type recorder struct {
	mu       sync.Mutex
	started  time.Time
	out      map[string]*Counter // usługi zewnętrzne, od startu
	in       map[string]*Counter // zapytania do nas, od startu
	day      string
	outToday map[string]*Counter // dzisiejsze (do limitów i historii)
	recent   []Call
}

var r = &recorder{started: time.Now(), out: map[string]*Counter{}, in: map[string]*Counter{}, outToday: map[string]*Counter{}}

var warsaw, _ = time.LoadLocation("Europe/Warsaw")

func today(t time.Time) string {
	if warsaw != nil {
		t = t.In(warsaw)
	}
	return t.Format("2006-01-02")
}

func (r *recorder) rollDay(now time.Time) {
	if d := today(now); d != r.day {
		r.day = d
		r.outToday = map[string]*Counter{}
	}
}

func get(m map[string]*Counter, k string) *Counter {
	c := m[k]
	if c == nil {
		c = &Counter{}
		m[k] = c
	}
	return c
}

// service - nazwa usługi po adresie (i ścieżce: kafelki TomTom liczą się osobno - osobny limit).
func Service(u *url.URL) string {
	h := u.Hostname()
	switch {
	case strings.Contains(h, "tomtom"):
		if strings.Contains(u.Path, "/map/") || strings.Contains(u.Path, "/tile/") {
			return "tomtom-tiles"
		}
		return "tomtom"
	case strings.Contains(h, "nominatim"):
		return "nominatim"
	case strings.Contains(h, "valhalla"):
		return "valhalla"
	case strings.Contains(h, "graphhopper"):
		return "graphhopper"
	case strings.Contains(h, "overpass"):
		return "overpass"
	case strings.Contains(h, "protomaps"):
		return "protomaps"
	}
	return h
}

// out - wywołanie zewnętrznego API. status 0 = błąd sieci.
func Out(u *url.URL, method string, status int, d time.Duration, bytes int64, err error) {
	now := time.Now()
	svc := Service(u)
	ms := d.Milliseconds()
	failed := err != nil || status == 0 || status >= 400
	errText := ""
	if err != nil {
		errText = redact(err.Error())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay(now)
	get(r.out, svc).add(ms, bytes, failed, errText, now)
	get(r.outToday, svc).add(ms, bytes, failed, errText, now)
	r.recent = append(r.recent, Call{Time: now, Service: svc, Method: method, Path: u.Host + u.Path, Status: status, Ms: ms, Bytes: bytes, Err: errText})
	if len(r.recent) > recentMax {
		r.recent = r.recent[len(r.recent)-recentMax:]
	}
}

// cached - odpowiedź z pamięci zamiast wywołania usługi.
func Cached(service string) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay(now)
	get(r.out, service).Cached++
	get(r.outToday, service).Cached++
}

// in - zapytanie do naszego serwera (wzorzec ścieżki, np. "POST /api/hptm/rides").
func In(route string, status int, d time.Duration, bytes int64) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	get(r.in, route).add(d.Milliseconds(), bytes, status >= 500, "", now)
}

// snapshot - kopia wszystkiego dla panelu.
type Snapshot struct {
	Started  time.Time          `json:"started"`
	Day      string             `json:"day"`
	Out      map[string]Counter `json:"out"`
	OutToday map[string]Counter `json:"out_today"`
	In       []InRoute          `json:"in"`
	Recent   []Call             `json:"recent"`
}

type InRoute struct {
	Route string `json:"route"`
	Counter
}

func Get() Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay(time.Now())
	s := Snapshot{Started: r.started, Day: r.day, Out: map[string]Counter{}, OutToday: map[string]Counter{}}
	for k, v := range r.out {
		s.Out[k] = *v
	}
	for k, v := range r.outToday {
		s.OutToday[k] = *v
	}
	for k, v := range r.in {
		s.In = append(s.In, InRoute{k, *v})
	}
	sort.Slice(s.In, func(a, b int) bool { return s.In[a].Requests > s.In[b].Requests })
	s.Recent = make([]Call, len(r.recent))
	for i, c := range r.recent { // najnowsze pierwsze
		s.Recent[len(r.recent)-1-i] = c
	}
	return s
}

// today - dzisiejsze sumy usług (do zapisu w bazie).
func Today() (string, map[string]Counter) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay(time.Now())
	m := map[string]Counter{}
	for k, v := range r.outToday {
		m[k] = *v
	}
	return r.day, m
}

// restore - dzisiejsze sumy z bazy po restarcie (żeby limit dzienny TomTom liczył się dalej).
func Restore(day string, m map[string]Counter) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay(time.Now())
	if day != r.day {
		return
	}
	for k, v := range m {
		c := v
		r.outToday[k] = &c
	}
}

// redact - wycina z komunikatu błędu wszystko od „?” do końca adresu (tam bywają klucze).
func redact(s string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, "?")
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		b.WriteString("?…")
		s = s[i+1:]
		j := strings.IndexAny(s, " \"'\n")
		if j < 0 {
			return b.String()
		}
		s = s[j:]
	}
}
