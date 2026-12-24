package admin

import (
	"net/http/httptest"
	"slices"
	"testing"
)

// TestDeletedAccountIsReported checks the session hears of an account exactly
// when its row is gone: a delete the database refused must not drop the
// connection of an account that still works.
func TestDeletedAccountIsReported(t *testing.T) {
	st, id := signedInStore(t)
	broken := New(closedStore(t), nil, nil, nil)
	for name, c := range map[string]struct {
		h    *Handler
		want []int64
	}{
		"deleted": {New(st, nil, nil, nil), []int64{id}},
		"refused": {broken, nil},
	} {
		var told []int64
		c.h.OnAccountDeleted(func(id int64) { told = append(told, id) })
		c.h.accountDelete(httptest.NewRecorder(), withID(postForm("/accounts/x/delete", nil), idString(id)))
		if !slices.Equal(told, c.want) {
			t.Errorf("%s: told %v, want %v", name, told, c.want)
		}
	}
}
