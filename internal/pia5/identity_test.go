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
