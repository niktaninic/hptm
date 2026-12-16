package main

import (
	"compress/gzip"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/hook"
)

// warstwa www przed wszystkim: nagłówki cache, gzip i ochrona panelu PocketBase, gdy serwer jest dostępny z internetu.

// ---- kto jest kim: zaufane proxy i kto może do /_/ (panel pocketbase) ----

// parseNets - "10.0.0.0/8, 192.168.1.5" → sieci (pojedynczy adres = /32 albo /128)
func parseNets(list string) []*net.IPNet {
	var out []*net.IPNet
	for _, c := range strings.Split(list, ",") {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if !strings.Contains(c, "/") {
			if ip := net.ParseIP(c); ip != nil {
				bits := 32
				if ip.To4() == nil {
					bits = 128
				}
				c = c + "/" + strconv.Itoa(bits)
			}
		}
		if _, n, err := net.ParseCIDR(c); err == nil {
			out = append(out, n)
		} else {
			log.Printf("bad network %q: %v", c, err)
		}
	}
	return out
}

func inNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// netPolicy - kto może do /_/ i komu wierzymy w X-Real-IP. osobny typ, żeby dało się to normalnie przetestować.
type netPolicy struct {
	admin   []*net.IPNet    // ADMIN_NETS: dokładnie to, co ustawisz. nic nie doklejamy po cichu
	deny    map[string]bool // ADMIN_DENY: pojedyncze adresy z tych sieci, których nie wpuszczamy
	proxies []*net.IPNet    // TRUSTED_PROXIES: tylko od nich bierzemy X-Real-IP / X-Forwarded-For
}

func newNetPolicy(adminNets, adminDeny, trustedProxies string) netPolicy {
	p := netPolicy{admin: parseNets(adminNets), deny: map[string]bool{}, proxies: parseNets(trustedProxies)}
	for _, ip := range strings.Split(adminDeny, ",") {
		if ip = strings.TrimSpace(ip); ip != "" {
			p.deny[ip] = true
		}
	}
	return p
}

// domyślnie: do /_/ tylko z localhosta i sieci prywatnych. proxy: localhost i sieci dockera (172.16/12), bo proxy
// na tym samym hoście łączy się do kontenera z bramki dockera. proxy gdzie indziej → TRUSTED_PROXIES na jego adres.
// proxy MUSI ustawiać X-Real-IP, inaczej wszyscy wyglądają jak ta bramka.
var policy = newNetPolicy(
	env("ADMIN_NETS", "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"),
	os.Getenv("ADMIN_DENY"),
	env("TRUSTED_PROXIES", "127.0.0.0/8,::1/128,172.16.0.0/12"),
)

func peerIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return net.ParseIP(host)
}

// sanitize - nagłówki z adresem klienta zostają tylko od zaufanego proxy. od kogokolwiek innego wylatują,
// zanim zobaczy je pocketbase (limit prób logowania) albo nasze /_/. inaczej każdy wpisze sobie 127.0.0.1.
func (p netPolicy) sanitize(r *http.Request) {
	if ip := peerIP(r); ip != nil && inNets(ip, p.proxies) {
		return
	}
	r.Header.Del("X-Real-IP")
	r.Header.Del("X-Forwarded-For")
	r.Header.Del("Forwarded")
}

// clientIP - adres klienta (po sanitize: X-Real-IP tylko od zaufanego proxy, inaczej adres połączenia)
func (p netPolicy) clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		if peer := peerIP(r); peer != nil && inNets(peer, p.proxies) {
			return ip
		}
	}
	if ip := peerIP(r); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

func (p netPolicy) adminAllowed(r *http.Request) bool {
	s := p.clientIP(r)
	ip := net.ParseIP(s)
	return ip != nil && !p.deny[s] && inNets(ip, p.admin)
}

// ---- gzip ----

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(nil, gzip.DefaultCompression); return w }}

func compressible(r *http.Request, ct string) bool {
	ct = strings.ToLower(ct)
	switch {
	case strings.HasPrefix(ct, "text/"), strings.Contains(ct, "json"), strings.Contains(ct, "javascript"),
		strings.Contains(ct, "svg"), strings.Contains(ct, "xml"), strings.Contains(ct, "wasm"):
		return true
	}
	// glify mapy (.pbf) przychodzą jako octet-stream - kompresują się o połowę
	return strings.HasPrefix(r.URL.Path, "/map/assets/") && strings.HasSuffix(r.URL.Path, ".pbf")
}

type gzWriter struct {
	http.ResponseWriter
	r       *http.Request
	gz      *gzip.Writer
	decided bool
}

func (w *gzWriter) decide(code int) {
	w.decided = true
	h := w.Header()
	if code != http.StatusOK || h.Get("Content-Encoding") != "" || h.Get("Content-Range") != "" || !compressible(w.r, h.Get("Content-Type")) {
		return
	}
	if n, err := strconv.Atoi(h.Get("Content-Length")); err == nil && n < 1024 {
		return
	}
	h.Del("Content-Length")
	h.Set("Content-Encoding", "gzip")
	h.Add("Vary", "Accept-Encoding")
	if et := h.Get("ETag"); strings.HasPrefix(et, `"`) {
		h.Set("ETag", "W/"+et) // inne bajty niż oryginał
	}
	w.gz = gzPool.Get().(*gzip.Writer)
	w.gz.Reset(w.ResponseWriter)
}

func (w *gzWriter) WriteHeader(code int) {
	if !w.decided {
		w.decide(code)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzWriter) Write(b []byte) (int, error) {
	if !w.decided {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", http.DetectContentType(b))
		}
		w.WriteHeader(http.StatusOK)
	}
	if w.gz != nil {
		return w.gz.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *gzWriter) Flush() {
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *gzWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *gzWriter) close() {
	if w.gz != nil {
		_ = w.gz.Close()
		gzPool.Put(w.gz)
		w.gz = nil
	}
}

// ---- middleware ----

// registerWeb - nagłówki adresu tylko od zaufanego proxy, /_/ tylko z ADMIN_NETS, cache przeglądarki, gzip.
func registerWeb(se *core.ServeEvent) {
	// najpierw ze wszystkich (przed limitem prób pocketbase, który czyta adres klienta z nagłówków)
	se.Router.Bind(&hook.Handler[*core.RequestEvent]{
		Id:       "hptmSanitizeClientIP",
		Priority: apis.DefaultRateLimitMiddlewarePriority - 100,
		Func: func(e *core.RequestEvent) error {
			policy.sanitize(e.Request)
			return e.Next()
		},
	})
	se.Router.BindFunc(func(e *core.RequestEvent) error {
		r := e.Request
		p := r.URL.Path

		// panel admina pocketbase tylko z zaufanych sieci, nawet jak reszta wisi w internecie
		if (p == "/_" || strings.HasPrefix(p, "/_/")) && !policy.adminAllowed(r) {
			return e.ForbiddenError(tr(e.Request, "panel pocketbase jest dostępny tylko z zaufanej sieci", "the pocketbase panel is only available from a trusted network"), nil)
		}

		h := e.Response.Header()
		switch {
		case strings.HasPrefix(p, "/assets/"): // pliki panelu z hashem w nazwie - nigdy się nie zmieniają
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		case p == "/" || p == "/index.html" || p == "/manifest.webmanifest":
			h.Set("Cache-Control", "no-cache") // zawsze sprawdź, czy nie ma nowej wersji panelu
		}

		if r.Method != http.MethodGet || r.Header.Get("Range") != "" || p == "/api/realtime" ||
			strings.HasPrefix(p, "/map/tiles/") || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			return e.Next()
		}
		gw := &gzWriter{ResponseWriter: e.Response, r: r}
		e.Response = gw
		defer gw.close()
		return e.Next()
	})
}

// hardenSettings - ustawienia PocketBase pod internet: prawdziwy adres klienta zza bramy i limity zapytań.
func hardenSettings(app core.App) {
	s := app.Settings()
	changed := false
	if len(s.TrustedProxy.Headers) == 0 {
		s.TrustedProxy.Headers = []string{"X-Real-IP"}
		changed = true
	}
	if !s.RateLimits.Enabled {
		s.RateLimits.Enabled = true
		if len(s.RateLimits.Rules) == 0 {
			s.RateLimits.Rules = []core.RateLimitRule{
				{Label: "*:auth", MaxRequests: 5, Duration: 10}, // logowanie - spowalnia zgadywanie hasła
				{Label: "*:create", MaxRequests: 30, Duration: 5},
				{Label: "/api/", MaxRequests: 600, Duration: 10},
			}
		}
		changed = true
	}
	if changed {
		if err := app.Save(s); err != nil {
			log.Println("settings:", err)
		}
	}
}
