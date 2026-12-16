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

// web layer in front of everything: cache headers, gzip and protecting the PocketBase panel when the server faces the internet.

// ---- who's who: trusted proxies and who may open /_/ (pocketbase panel) ----

// parseNets - "10.0.0.0/8, 192.168.1.5" → networks (a single address = /32 or /128)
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

// netPolicy - who may open /_/ and whose X-Real-IP we believe. a separate type so it can be tested properly.
type netPolicy struct {
	admin   []*net.IPNet    // ADMIN_NETS: exactly what you set. nothing gets quietly appended
	deny    map[string]bool // ADMIN_DENY: single addresses from those networks that we keep out
	proxies []*net.IPNet    // TRUSTED_PROXIES: the only ones we take X-Real-IP / X-Forwarded-For from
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

// default: /_/ only from localhost and private networks. proxies: localhost and docker networks (172.16/12), because
// a proxy on the same host connects to the container from the docker gateway. proxy elsewhere → TRUSTED_PROXIES to its address.
// the proxy MUST set X-Real-IP, otherwise everyone looks like that gateway.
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

// sanitize - client address headers stay only from a trusted proxy. from anyone else they're dropped
// before pocketbase (login rate limit) or our /_/ see them. otherwise anyone could claim 127.0.0.1.
func (p netPolicy) sanitize(r *http.Request) {
	if ip := peerIP(r); ip != nil && inNets(ip, p.proxies) {
		return
	}
	r.Header.Del("X-Real-IP")
	r.Header.Del("X-Forwarded-For")
	r.Header.Del("Forwarded")
}

// clientIP - client address (after sanitize: X-Real-IP only from a trusted proxy, else the connection address)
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
	// map glyphs (.pbf) come as octet-stream - they compress by half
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
		h.Set("ETag", "W/"+et) // different bytes than the original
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

// registerWeb - client address headers only from a trusted proxy, /_/ only from ADMIN_NETS, browser cache, gzip.
func registerWeb(se *core.ServeEvent) {
	// first of all (before pocketbase's rate limiter, which reads the client address from the headers)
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

		// pocketbase admin panel only from trusted networks, even when the rest faces the internet
		if (p == "/_" || strings.HasPrefix(p, "/_/")) && !policy.adminAllowed(r) {
			return e.ForbiddenError(tr(e.Request, "panel pocketbase jest dostępny tylko z zaufanej sieci", "the pocketbase panel is only available from a trusted network"), nil)
		}

		h := e.Response.Header()
		switch {
		case strings.HasPrefix(p, "/assets/"): // panel files with a hash in the name - never change
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		case p == "/" || p == "/index.html" || p == "/manifest.webmanifest":
			h.Set("Cache-Control", "no-cache") // always check for a new panel version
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

// hardenSettings - PocketBase settings for the internet: the real client address from behind the gateway and rate limits.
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
				{Label: "*:auth", MaxRequests: 5, Duration: 10}, // login - slows down password guessing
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
