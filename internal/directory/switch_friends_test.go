package directory

import (
	"context"
	"testing"
	"time"

	accountv1 "github.com/openpak/account-api/openpak/account/v1"
	"google.golang.org/grpc"
)

type friendCore struct {
	accountv1.SessionsClient
	accountv1.SocialClient
	live               *accountv1.ResolveSessionResponse
	rel                accountv1.Relationship
	relErr, sessionErr error
}

func (c *friendCore) RegisterSession(_ context.Context, r *accountv1.RegisterSessionRequest, _ ...grpc.CallOption) (*accountv1.RegisterSessionResponse, error) {
	c.live = &accountv1.ResolveSessionResponse{SessionId: "lease", Namespace: r.Namespace, EndpointRef: r.EndpointRef}
	return &accountv1.RegisterSessionResponse{SessionId: "lease"}, nil
}
func (c *friendCore) ResolveSession(_ context.Context, r *accountv1.ResolveSessionRequest, _ ...grpc.CallOption) (*accountv1.ResolveSessionResponse, error) {
	if r.AccountId != "host" || r.TitleId != "g44" {
		return nil, context.Canceled
	}
	return c.live, c.sessionErr
}
func (c *friendCore) GetRelationship(_ context.Context, r *accountv1.GetRelationshipRequest, _ ...grpc.CallOption) (*accountv1.GetRelationshipResponse, error) {
	if r.AccountId != "host" || r.OtherId != "guest" {
		return nil, context.Canceled
	}
	return &accountv1.GetRelationshipResponse{Relationship: c.rel}, c.relErr
}

func TestSwitchFriendLease(t *testing.T) {
	const id = "switch:72:friends:0123456789abcdef"
	c := &friendCore{rel: accountv1.Relationship_RELATIONSHIP_FRIENDS}
	p := CorePresence{Sessions: c}
	allowed := func(game string) bool { return p.AllowsSwitchFriend(t.Context(), c, game, 44, "host", "guest") }
	if allowed(id) {
		t.Fatal("missing lease")
	}
	if _, err := p.Register(t.Context(), "host", "g44", id, time.Minute); err != nil || !allowed(id) {
		t.Fatal("live friend rejected", err)
	}
	for _, bad := range []string{"switch:72:friends:0123456789abcdee", "switch:73:friends:0123456789abcdef", "switch:72:92:0123456789abcdef", "switch:72:friends", "switch:072:friends:0123456789abcdef", "switch:0:friends:0123456789abcdef"} {
		if allowed(bad) {
			t.Fatal("wrong listing", bad)
		}
	}
	if p.AllowsSwitchFriend(t.Context(), c, id, 45, "host", "guest") || p.AllowsSwitchFriend(t.Context(), c, id, 44, "host", "host") {
		t.Fatal("different gathering or self")
	}
	for rel := range accountv1.Relationship_name {
		c.rel = accountv1.Relationship(rel)
		if allowed(id) != (c.rel == accountv1.Relationship_RELATIONSHIP_FRIENDS) {
			t.Fatal("relationship", c.rel)
		}
	}
	c.rel = accountv1.Relationship_RELATIONSHIP_FRIENDS
	c.relErr = context.DeadlineExceeded
	if allowed(id) {
		t.Fatal("unavailable social graph")
	}
	c.relErr = nil
	c.sessionErr = context.Canceled
	if allowed(id) {
		t.Fatal("expired lease")
	}
	c.sessionErr = nil
	c.live.Namespace = "switch"
	if allowed(id) {
		t.Fatal("other network")
	}
	if _, err := p.Register(t.Context(), "host", "g44", "switch:72:92", time.Minute); err != nil || c.live.EndpointRef != "minecraft:bridge:g44" || allowed(id) {
		t.Fatal("paired listing changed")
	}
}
