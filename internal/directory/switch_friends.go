package directory

import (
	"context"
	"encoding/hex"
	"strconv"
	"strings"

	accountv1 "github.com/openpak/account-api/openpak/account/v1"
)

// FriendWorld recognizes only an explicit friends listing. Never interpret
// an absent, malformed or zero paired guest as permission to join.
func FriendWorld(game string) uint32 {
	f := strings.Split(game, ":")
	if len(f) != 4 || f[0] != "switch" || f[2] != "friends" || len(f[3]) != 16 {
		return 0
	}
	if _, err := hex.DecodeString(f[3]); err != nil {
		return 0
	}
	gid, err := strconv.ParseUint(f[1], 10, 32)
	if err != nil || strconv.FormatUint(gid, 10) != f[1] {
		return 0
	}
	return uint32(gid)
}

// The title stays g<Wii U gathering> for friend presence. Bind its lease
// to this specific Switch world and generation, including across reloads.
func presenceEndpoint(title, game string) string {
	endpoint := "minecraft:bridge:" + title
	if FriendWorld(game) != 0 {
		endpoint += ":" + game
	}
	return endpoint
}

func (c CorePresence) AllowsSwitchFriend(ctx context.Context, social accountv1.SocialClient, game string, gathering uint32, host, guest string) bool {
	if c.Sessions == nil || social == nil || FriendWorld(game) == 0 || gathering == 0 || host == "" || guest == "" || host == guest {
		return false
	}
	rel, err := social.GetRelationship(ctx, &accountv1.GetRelationshipRequest{AccountId: host, OtherId: guest})
	if err != nil || rel.GetRelationship() != accountv1.Relationship_RELATIONSHIP_FRIENDS {
		return false
	}
	title := "g" + strconv.FormatUint(uint64(gathering), 10)
	live, err := c.Sessions.ResolveSession(ctx, &accountv1.ResolveSessionRequest{AccountId: host, TitleId: title})
	return err == nil && live.GetNamespace() == "minecraft" && live.GetSessionId() != "" && live.GetEndpointRef() == presenceEndpoint(title, game)
}
