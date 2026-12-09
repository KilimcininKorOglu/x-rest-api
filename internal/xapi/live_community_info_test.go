//go:build live

package xapi

import "testing"

// TestLiveCommunityInfo reads real Communities with CommunityByRestId and checks
// the typed fields x.com sent for every measured Community (id, name, members,
// join policy, role, creator, rules), then checks an id x.com has no Community
// for gives nil and no error.
func TestLiveCommunityInfo(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	for _, id := range liveCommunityIDs {
		cm, err := c.CommunityInfo(id)
		if err != nil {
			t.Fatalf("CommunityInfo(%s): %v", id, err)
		}
		checkLiveCommunity(t, id, cm)
	}
	cm, err := c.CommunityInfo("1")
	if err != nil || cm != nil {
		t.Errorf("CommunityInfo(1) = %+v, %v; want nil, nil", cm, err)
	}
}

func checkLiveCommunity(t *testing.T, id string, cm *Community) {
	t.Helper()
	if cm == nil {
		t.Fatalf("CommunityInfo(%s) = nil; want the Community", id)
	}
	creator := ""
	if cm.Creator != nil {
		creator = cm.Creator.ScreenName
	}
	set := map[string]bool{"id": cm.ID == id, "name": cm.Name != "", "members": cm.MemberCount > 0,
		"join policy": cm.JoinPolicy != "", "role": cm.Role != "", "creator": creator != "",
		"rules": len(cm.Rules) > 0, "created_at": cm.CreatedAt != ""}
	for field, ok := range set {
		if !ok {
			t.Errorf("CommunityInfo(%s): %s missing in %+v", id, field, cm)
		}
	}
	t.Logf("%s: %d members, %d moderators, %s, %d rules, %d preview, banner %t",
		id, cm.MemberCount, cm.ModeratorCount, cm.JoinPolicy, len(cm.Rules), len(cm.MembersPreview), cm.BannerURL != "")
}
