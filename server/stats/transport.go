package stats

import (
	"io"
	"net/http"
	"time"
)

// transport - http.RoundTripper, który liczy każde wywołanie (czas, status, bajty). do klientów HTTP serwera.
type Transport struct{ Base http.RoundTripper }

func (t Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	start := time.Now()
	resp, err := base.RoundTrip(req)
	if err != nil {
		Out(req.URL, req.Method, 0, time.Since(start), 0, err)
		return nil, err
	}
	// czas i bajty liczymy po przeczytaniu treści (inaczej duże odpowiedzi wyglądałyby na szybkie)
	resp.Body = &countingBody{ReadCloser: resp.Body, done: func(n int64, readErr error) {
		Out(req.URL, req.Method, resp.StatusCode, time.Since(start), n, readErr)
	}}
	return resp, nil
}

type countingBody struct {
	io.ReadCloser
	n      int64
	done   func(int64, error)
	called bool
	err    error
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.n += int64(n)
	if err != nil && err != io.EOF {
		b.err = err
	}
	return n, err
}

func (b *countingBody) Close() error {
	if !b.called {
		b.called = true
		b.done(b.n, b.err)
	}
	return b.ReadCloser.Close()
}

// client - klient HTTP z liczeniem.
func Client(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: Transport{}}
}
