package pia5

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestStationFullPID(t *testing.T) {
	loc := Loc{Addr: netip.MustParseAddrPort("192.0.2.1:3658"), PID: 0xabcd000011223344, CID: 12, RVCID: 55}
	req := connRequest{DestPID: 0xbeef000011223344, Public: loc, Private: loc}
	got, ok := parseConnRequest(req.marshal())
	if !ok || got.DestPID != req.DestPID || got.Public != loc || got.Private != loc {
		t.Fatal("station ID lost")
	}
	if binary.BigEndian.Uint64(connResponse(8, loc.PID, loc.CID, 7)[5:]) != loc.PID {
		t.Fatal("response PID lost")
	}
	p := &Peer{}
	p.stationMsg(req.marshal())
	if p.haveReq {
		t.Fatal("Wii U accepted a truncated player ID")
	}
}

func TestPassiveJoinPinsProbeSource(t *testing.T) {
	c, _ := NewCipher(make([]byte, 32), 22)
	out := &sink{c: c}
	host := netip.MustParseAddrPort("192.0.2.1:4500")
	other := netip.MustParseAddrPort("192.0.2.1:4501")
	j := Joiner{Passive: true, Conn: out, Cipher: c, Self: netip.MustParseAddrPort("192.0.2.2:22970"), PID: 0xbeef000011223344, HostPID: 0xabcd000011223344}
	j.init()
	j.kick()
	reply := Message{Proto: ProtoProbe, Port: 2, Payload: probePayload(1, probeReply, uint64(j.CID)<<8)}
	j.message(other, reply)
	if j.traversed || len(out.take()) != 0 {
		t.Fatal("unsolicited probe reply selected a host")
	}
	j.message(host, Message{Proto: ProtoProbe, Port: 1, Payload: probePayload(1, probeRequest, 42)})
	if len(out.take()) != 3 {
		t.Fatal("expected a reply and two probes")
	}
	j.message(other, reply)
	if j.traversed || len(out.take()) != 0 {
		t.Fatal("second endpoint replaced host")
	}
	j.message(host, reply)
	msgs := out.take()
	if !j.traversed || j.Host != host || len(msgs) != 1 {
		t.Fatal("missing connection request")
	}
	req, ok := parseConnRequest(msgs[0].Payload)
	if !ok || req.Public.PID != j.PID || req.DestPID != j.HostPID {
		t.Fatal("station identities changed")
	}
}

func TestSwitchHostRequiresBothFullIDs(t *testing.T) {
	const host, guest = 0x1234000000000001, 0x1234000000000002
	h := NewSwitchHost(nil, netip.MustParseAddrPort("192.0.2.1:22970"), host, guest, func(netip.AddrPort, Header, [8]byte, []Message) {})
	loc := Loc{Addr: netip.MustParseAddrPort("192.0.2.2:30000"), PID: guest}
	for i := range 4 {
		req := connRequest{DestPID: host, Public: loc, Private: loc}
		switch i {
		case 0:
			req.Public.PID = 2
		case 1:
			req.Private.PID = 2
		case 2:
			req.DestPID = 1
		}
		p := &Peer{h: h, Addr: loc.Addr}
		p.stationMsg(req.marshal())
		if p.haveReq != (i == 3) {
			t.Fatalf("station case %d", i)
		}
	}
}

func TestSwitchResponseAckAtEnd(t *testing.T) {
	var got []byte
	h := NewSwitchHost(nil, netip.MustParseAddrPort("192.0.2.1:22970"), 1, 2, func(_ netip.AddrPort, _ Header, _ [8]byte, m []Message) { got = m[0].Payload })
	p := &Peer{h: h, haveReq: true, respSent: true}
	response := make([]byte, 840)
	response[0] = 2
	binary.BigEndian.PutUint32(response[836:], 1234)
	p.stationMsg(response)
	if len(got) != 8 || got[0] != 5 || binary.BigEndian.Uint32(got[4:]) != 1234 {
		t.Fatal("wrong Switch station acknowledgement")
	}
}

func TestSwitchHostReturnsGuestLocation(t *testing.T) {
	var response []byte
	h := NewSwitchHost(nil, netip.MustParseAddrPort("192.0.2.1:22970"), 1, 2, func(_ netip.AddrPort, _ Header, _ [8]byte, m []Message) { response = m[0].Payload })
	loc := Loc{Addr: netip.MustParseAddrPort("192.0.2.2:30000"), PID: 2}
	req := connRequest{DestPID: 1, Public: loc, Private: loc, Version: 8}
	data := req.marshal()
	data[17+23] = 30
	p := &Peer{h: h, Addr: loc.Addr}
	p.stationMsg(data)
	if got := p.stations(); len(got) != 144 || got[72+23] != 30 || got[142] != 1 {
		t.Fatal("Switch guest station changed")
	}
	p.stationMsg(connResponse(8, 1, 1, 44))
	if len(response) != 840 || response[3] != 4 || binary.BigEndian.Uint32(response[836:]) != p.ourAck+1 {
		t.Fatal("Switch response format")
	}
}
