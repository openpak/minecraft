package directory

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSwitchWorlds(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`[{"gathering":3,"host_account":"acct","players":2,"max_participants":8,"open":true,"policy":1,"restricted":true,"title_version":"v","application_buffer":"00ab"}]`, true},
		{`[]`, true}, {`null`, false}, {`[{"gathering":2,"host_pid":3,"participants":[3]}]`, false},
		{`[{"gathering":2,"host_account":"acct","players":1,"application_buffer":"zz"}]`, false},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.Path != "/internal/minecraft/gatherings" || r.Header.Get("X-Internal-Key") != "test" {
				t.Error("wrong request")
			}
			fmt.Fprint(w, tc.body)
		}))
		rows, err := SwitchWorlds(context.Background(), s.URL+"/", "test")
		s.Close()
		if (err == nil) != tc.valid {
			t.Fatalf("%s: %v", tc.body, err)
		}
		if tc.valid && tc.body != "[]" && (len(rows) != 1 || rows[0].Buffer != "00ab" || !rows[0].Restricted || rows[0].Policy != 1 || rows[0].Account != "acct") {
			t.Fatal(rows)
		}
	}
}
