package directory

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSwitchLinkedWiiUName(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
		want   string
	}{
		{`{"nnid":"Player_1","pid":77}`, 200, "Player_1"},
		{`{"nnid":"Player_1","pid":78}`, 200, ""},
		{`{"nnid":"bad\u0000name","pid":77}`, 200, ""},
		{`{"nnid":"12345678901234567","pid":77}`, 200, ""},
		{`{"pid":77}`, 200, ""},
		{`{"error":"not linked"}`, 404, ""},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/internal/wiiu-nnid" || r.URL.Query().Get("account_id") != "acct+1" || r.Header.Get("X-Internal-Key") != "test" {
				t.Error("wrong identity request")
			}
			w.WriteHeader(tc.status)
			io.WriteString(w, tc.body)
		}))
		w := WiiU{ResolveURL: srv.URL, ResolveKey: "test"}
		got, err := w.LinkedWiiUName(context.Background(), "acct+1", 77)
		srv.Close()
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("got %q, %v for %s", got, err, tc.body)
		}
	}
}
