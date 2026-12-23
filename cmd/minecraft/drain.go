package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/openpak/minecraft/internal/relay"
)

func drainHandler(r *relay.Relay) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if !r.BeginUpdate() {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// Run inside the container so the service credential stays there.
func drain() error {
	_, port, err := net.SplitHostPort(env("MINECRAFT_HTTP_ADDR", ":20270"))
	key := os.Getenv("MINECRAFT_INTERNAL_KEY")
	if err != nil || key == "" {
		return errors.New("missing relay settings")
	}
	req, err := http.NewRequest(http.MethodPost, "http://127.0.0.1:"+port+"/internal/drain", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusNoContent:
		fmt.Println("idle")
	case http.StatusConflict:
		fmt.Println("busy")
	default:
		return fmt.Errorf("relay drain HTTP %d", res.StatusCode)
	}
	return nil
}
