package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// UseLocalListing publishes only to the private account listener on the bridge.
func (s *SwitchHostTrial) UseLocalListing(key string) {
	client := http.Client{Timeout: 9 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	listing := func(method string) func(context.Context, SwitchListing) error {
		return func(ctx context.Context, l SwitchListing) error {
			body, _ := json.Marshal(l)
			req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:20070/internal/minecraft/listing", bytes.NewReader(body))
			if err != nil {
				return err
			}
			req.Header.Set("X-Internal-Key", key)
			req.Header.Set("Content-Type", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return errors.New("presence unavailable")
			}
			defer resp.Body.Close()
			if resp.StatusCode != 204 {
				return fmt.Errorf("presence HTTP %d", resp.StatusCode)
			}
			return nil
		}
	}
	s.Publish, s.Withdraw = listing(http.MethodPut), listing(http.MethodDelete)
}
