package relay

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/openpak/minecraft/internal/pia5"
)

// SwitchGuest is used by a trusted caller after authenticating the guest.
type SwitchGuest struct {
	URL, Key, HostAccount, GuestAccount string
	Gathering                           uint32
	Public                              netip.Addr
	Bind                                netip.Addr
	OnDatagram                          func(int, bool)
	Debug                               func(uint8, uint8, int)
	OnGame                              func([]byte)
	OnJoined                            func(*pia5.Joiner)
}

type switchAdmission struct {
	Probe     string `json:"probe,omitempty"`
	Gathering uint32 `json:"gathering"`
	AppField  string `json:"app_field"`
	Joined    bool   `json:"joined"`
	Host      uint64 `json:"host_pid"`
	Guest     uint64 `json:"guest_pid"`
	Key       []byte `json:"session_key"`
}

func (s SwitchGuest) request(ctx context.Context, method string, body []byte) (switchAdmission, error) {
	return s.reservation(ctx, method, "peer", body)
}
func (s SwitchGuest) reservation(ctx context.Context, method, path string, body []byte) (switchAdmission, error) {
	var a switchAdmission
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.URL, "/")+"/internal/minecraft/"+path, bytes.NewReader(body))
	if err != nil {
		return a, errors.New("invalid Switch listener URL")
	}
	req.Header.Set("Authorization", "Bearer "+s.Key)
	req.Header.Set("Content-Type", "application/json")
	// Admission makes three identity requests sequentially, each with a 5s deadline.
	timeout := 16 * time.Second
	if method == http.MethodDelete {
		timeout = 5 * time.Second
	}
	client := http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return a, errors.New("Switch listener unavailable")
	}
	defer res.Body.Close()
	if method == http.MethodDelete && res.StatusCode == 204 {
		return a, nil
	}
	if res.StatusCode != 200 || method != http.MethodPut {
		return a, fmt.Errorf("Switch reservation HTTP %d", res.StatusCode)
	}
	if json.NewDecoder(io.LimitReader(res.Body, 2048)).Decode(&a) != nil || a.Host == 0 || a.Guest == 0 || a.Host == a.Guest || len(a.Key) != 32 {
		return a, errors.New("invalid Switch reservation")
	}
	return a, nil
}

// Run binds the advertised port before registration so even an immediate
// probe is queued. A failed renewal or a changed session ends the connection.
func (s SwitchGuest) Run(ctx context.Context) error {
	if s.URL == "" || s.Key == "" || s.Gathering == 0 || s.HostAccount == "" || s.GuestAccount == "" || s.HostAccount == s.GuestAccount || !s.Public.Is4() || s.Public.IsUnspecified() {
		return errors.New("missing or invalid Switch guest configuration")
	}
	if s.Bind.IsValid() && !s.Bind.Is4() {
		return errors.New("Switch bind address must be IPv4")
	}
	for p := uint16(22970); p <= 22979; p++ {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: s.Bind.AsSlice(), Port: int(p)})
		if err != nil {
			continue
		}
		defer conn.Close()
		return s.run(ctx, conn, p)
	}
	return errors.New("no available Switch bridge port")
}

func (s SwitchGuest) run(ctx context.Context, conn net.PacketConn, port uint16) (err error) {
	var id [20]byte
	rand.Read(id[:])
	cid := binary.BigEndian.Uint32(id[16:]) | 1
	body, _ := json.Marshal(map[string]any{"gathering": s.Gathering, "host_account": s.HostAccount, "guest_account": s.GuestAccount, "cid": cid, "port": port, "lease": hex.EncodeToString(id[:16])})
	defer func() {
		_, releaseErr := s.request(context.WithoutCancel(ctx), http.MethodDelete, body)
		if releaseErr != nil {
			err = errors.Join(err, releaseErr)
		}
	}()
	a, err := s.request(ctx, http.MethodPut, body)
	if err != nil {
		return err
	}
	cipher, err := pia5.NewCipher(a.Key, s.Gathering)
	if err != nil {
		return err
	}
	joined := make(chan struct{})
	j := &pia5.Joiner{
		Conn: conn, Cipher: cipher, PID: a.Guest, HostPID: a.Host,
		CID: cid, RVCID: 65521, Self: netip.AddrPortFrom(s.Public, port),
		Passive: true, Debug: s.Debug, OnDatagram: s.OnDatagram,
		Joined: joined, OnGame: s.OnGame,
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var runErr error
	go func() { defer close(done); runErr = j.Run(ctx) }()
	defer func() { cancel(); <-done }()
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-joined:
			joined = nil
			if s.OnJoined != nil {
				s.OnJoined(j)
			}
		case <-ctx.Done():
			return ctx.Err()
		case <-done:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return runErr
		case <-tick.C:
			next, err := s.request(ctx, http.MethodPut, body)
			if err != nil {
				return err
			}
			if a.Host != next.Host || a.Guest != next.Guest || !bytes.Equal(a.Key, next.Key) {
				return errors.New("Switch reservation changed")
			}
		}
	}
}
