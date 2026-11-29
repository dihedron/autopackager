package source

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// SPEC-005 fix 9: a server that stops sending does not hold the run.
func TestStalledDownload(t *testing.T) {
	old := stallLimit
	stallLimit = 500 * time.Millisecond
	t.Cleanup(func() { stallLimit = old })
	release := make(chan struct{})
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send := func() {
			_, _ = w.Write([]byte("x"))
			w.(http.Flusher).Flush()
		}
		switch r.URL.Path {
		case "/silent":
		case "/stops":
			send()
		case "/slow": // longer than the limit in all, never silent that long
			for range 8 {
				send()
				time.Sleep(100 * time.Millisecond)
			}
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(release) }) // runs first: Close waits for the handlers

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, path := range []string{"/silent", "/stops"} {
		if _, err := document(ctx, s.Client(), s.URL+path); err == nil || !strings.Contains(err.Error(), "no data") {
			t.Errorf("%s: %v", path, err)
		}
	}
	if b, err := document(ctx, s.Client(), s.URL+"/slow"); err != nil || string(b) != "xxxxxxxx" {
		t.Errorf("slow: %q %v", b, err)
	}
}
