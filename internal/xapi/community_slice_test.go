package xapi

import "testing"

// slicePayload builds a community slice response in the shape x.com returns for
// membersSliceTimeline_Query and moderatorsSliceTimeline_Query:
// data.communityResults.result.<slice>.{items_results[].result, slice_info}.
func slicePayload(slice string, items []any, sliceInfo map[string]any) map[string]any {
	return map[string]any{"data": map[string]any{"communityResults": map[string]any{
		"result": map[string]any{
			"__typename": "Community",
			slice:        map[string]any{"items_results": items, "slice_info": sliceInfo},
		},
	}}}
}

func sliceUser(restID, handle string) map[string]any {
	return map[string]any{"id": "VXNlclJlc3VsdHM6" + restID, "result": map[string]any{
		"__typename": "User",
		"rest_id":    restID,
		"core":       map[string]any{"screen_name": handle, "name": handle},
	}}
}

// TestCommunitySliceUsersReadsMembers checks that every user in items_results is
// returned in order with the slice's next_cursor.
func TestCommunitySliceUsersReadsMembers(t *testing.T) {
	payload := slicePayload("members_slice",
		[]any{sliceUser("1001", "member_one"), sliceUser("1002", "member_two")},
		map[string]any{"next_cursor": "CURSOR-2"})
	users, cur := communitySliceUsers("members_slice")(payload)
	if len(users) != 2 || users[0].RestID != "1001" || users[1].ScreenName != "member_two" {
		t.Fatalf("users = %+v, want member_one and member_two", users)
	}
	if cur != "CURSOR-2" {
		t.Errorf("cursor = %q, want CURSOR-2", cur)
	}
}

// TestCommunitySliceUsersLastPage checks an empty slice_info (the moderators
// reply) gives no cursor, so pagination stops.
func TestCommunitySliceUsersLastPage(t *testing.T) {
	payload := slicePayload("moderators_slice", []any{sliceUser("2001", "mod_one")}, map[string]any{})
	users, cur := communitySliceUsers("moderators_slice")(payload)
	if len(users) != 1 || users[0].RestID != "2001" {
		t.Fatalf("users = %+v, want mod_one", users)
	}
	if cur != "" {
		t.Errorf("cursor = %q, want none on the last page", cur)
	}
}

// TestCommunitySliceUsersSkipsBadItems checks items without a user result or a
// rest_id are dropped instead of returned as empty users.
func TestCommunitySliceUsersSkipsBadItems(t *testing.T) {
	noRestID := sliceUser("", "no_id")
	payload := slicePayload("members_slice",
		[]any{map[string]any{"id": "x"}, noRestID, "not-an-object", sliceUser("3001", "kept")},
		map[string]any{"next_cursor": "C"})
	users, _ := communitySliceUsers("members_slice")(payload)
	if len(users) != 1 || users[0].RestID != "3001" {
		t.Errorf("users = %+v, want only the item with a rest_id", users)
	}
}

// TestCommunitySliceUsersOtherSlice checks the parser reads only its own slice:
// a moderators parser given a members reply, or a reply without the community,
// returns nothing.
func TestCommunitySliceUsersOtherSlice(t *testing.T) {
	members := slicePayload("members_slice", []any{sliceUser("4001", "m")}, map[string]any{"next_cursor": "C"})
	for name, payload := range map[string]map[string]any{
		"other slice": members,
		"no data":     {"data": map[string]any{}},
	} {
		if users, cur := communitySliceUsers("moderators_slice")(payload); len(users) != 0 || cur != "" {
			t.Errorf("%s: users = %+v, cursor = %q; want none", name, users, cur)
		}
	}
}
