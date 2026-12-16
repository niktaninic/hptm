// package stats - counters for the dev panel: external API calls (TomTom, Nominatim, Valhalla...),
// cache hits and incoming requests. in memory since start + daily totals (saved by main).
// query strings are never stored - API keys live there.
package stats

import (
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// call - one call (for the recent list).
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

// counter - totals for one service or path.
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
	out      map[string]*Counter // external services, since start
	in       map[string]*Counter // requests to us, since start
	day      string
	outToday map[string]*Counter // today's (for limits and history)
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

// service - service name from the url (and path: TomTom tiles count separately - separate limit).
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

// out - an external API call. status 0 = network error.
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

// cached - a response from cache instead of calling the service.
func Cached(service string) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay(now)
	get(r.out, service).Cached++
	get(r.outToday, service).Cached++
}

// in - a request to our server (path pattern, e.g. "POST /api/hptm/rides").
func In(route string, status int, d time.Duration, bytes int64) {
	now := time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	get(r.in, route).add(d.Milliseconds(), bytes, status >= 500, "", now)
}

// snapshot - a copy of everything for the panel.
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
	for i, c := range r.recent { // newest first
		s.Recent[len(r.recent)-1-i] = c
	}
	return s
}

// today - today's service totals (to save in the db).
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

// restore - today's totals from the db after a restart (so the TomTom daily limit keeps counting).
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

// redact - cuts everything from "?" to the end of the url out of an error message (keys live there).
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
