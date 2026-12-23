package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openpak/minecraft/internal/relay"
)

func TestRelayDrain(t *testing.T) {
	handler := drainHandler(new(relay.Relay))
	for _, want := range []int{204, 409} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequest(http.MethodPost, "/internal/drain", nil))
		if w.Code != want {
			t.Fatalf("status %d want %d", w.Code, want)
		}
	}
	for _, code := range []int{204, 409, 401, 500, 307} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/internal/drain" || r.Header.Get("Authorization") != "Bearer test" {
				t.Error("wrong request")
			}
			w.WriteHeader(code)
		}))
		t.Setenv("MINECRAFT_HTTP_ADDR", s.Listener.Addr().String())
		t.Setenv("MINECRAFT_INTERNAL_KEY", "test")
		err := drain()
		s.Close()
		if (err == nil) != (code == 204 || code == 409) {
			t.Fatalf("response %d: %v", code, err)
		}
	}
}
