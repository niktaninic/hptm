package routing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"hptm/server/stats"
)

// bez danych osobowych w nagłówkach - sama nazwa programu.
const userAgent = "hptm/0.1"

var httpClient = stats.Client(60 * time.Second)

func postJSON(ctx context.Context, url string, body, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return do(req, out)
}

func getJSON(ctx context.Context, url string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	return do(req, out)
}

func do(req *http.Request, out any) error {
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "pl")
	resp, err := httpClient.Do(req)
	if err != nil {
		// błąd z net/http ma w sobie cały adres - razem z kluczem API; zostawiamy samą nazwę serwera
		var ue *url.Error
		if errors.As(err, &ue) {
			return fmt.Errorf("%s: %v", req.URL.Host, ue.Err)
		}
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		if len(body) > 300 {
			body = body[:300]
		}
		return fmt.Errorf("%s: HTTP %d: %s", req.URL.Host, resp.StatusCode, body)
	}
	return json.Unmarshal(body, out)
}
