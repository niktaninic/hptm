package main

import (
	"net/http"
	"os"
	"strings"
)

// tr - polish or english for whoever is asking: Accept-Language starting with "pl" gets polish, anyone else english.
// the panel and the app send their chosen language in that header.
func tr(r *http.Request, pl, en string) string {
	if r != nil && strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language"))), "pl") {
		return pl
	}
	return en
}

// NTFY_LANG - language of push notifications (there's no request to take it from). pl or en (default).
var ntfyPolish = strings.HasPrefix(strings.ToLower(os.Getenv("NTFY_LANG")), "pl")

func trNtfy(pl, en string) string {
	if ntfyPolish {
		return pl
	}
	return en
}
