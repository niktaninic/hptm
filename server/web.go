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

	"github.com/pocketbase/pocketbase/core"
)

// warstwa www przed wszystkim: nagłówki cache, gzip i ochrona panelu PocketBase, gdy serwer jest dostępny z internetu.

// ---- kto może do /_/ (panel pocketbase) ----

// ADMIN_NETS - sieci, z których wolno wejść do /_/ (np. vpn). domyślnie tylko localhost i sieci prywatne.
// ADMIN_DENY - pojedyncze adresy z tych sieci, których nie wpuszczamy (np. router, który natuje ruch z internetu).
var wgNets = func() []*net.IPNet {
	def := "127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
	var out []*net.IPNet
	for _, c := range strings.Split(env("ADMIN_NETS", def)+",127.0.0.0/8,::1/128,172.16.0.0/12", ",") {
		if _, n, err := net.ParseCIDR(strings.TrimSpace(c)); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

var wgDenied = func() map[string]bool {
	m := map[string]bool{}
	for _, ip := range strings.Split(os.Getenv("ADMIN_DENY"), ",") {
		if ip = strings.TrimSpace(ip); ip != "" {
			m[ip] = true
		}
	}
	return m
}()

// clientIP - adres klienta: za reverse proxy nagłówek X-Real-IP (serwer ma być osiągalny tylko przez proxy!), inaczej adres połączenia.
func clientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func fromWG(r *http.Request) bool {
	s := clientIP(r)
	ip := net.ParseIP(s)
	if ip == nil || wgDenied[s] {
		return false
	}
	for _, n := range wgNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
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

// registerWeb - cache przeglądarki, gzip, /_/ tylko z ADMIN_NETS.
func registerWeb(se *core.ServeEvent) {
	se.Router.BindFunc(func(e *core.RequestEvent) error {
		r := e.Request
		p := r.URL.Path

		// panel admina pocketbase tylko z zaufanych sieci, nawet jak reszta wisi w internecie
		if (p == "/_" || strings.HasPrefix(p, "/_/")) && !fromWG(r) {
			return e.ForbiddenError("panel pocketbase jest dostępny tylko z zaufanej sieci", nil)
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
			log.Println("ustawienia:", err)
		}
	}
}
