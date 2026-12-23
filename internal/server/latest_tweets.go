package server

import (
	"errors"
	"fmt"
	"net/http"

	"x-rest-api/internal/xapi"
)

// usersLatest serves POST /v1/users/latest-tweets: the most recent tweet of
// each user, in the order given (ids first, then handles). x.com has no batch
// read for this, so each user is a UserTweets request of its own, sent one after
// another and each on the next account in rotation. The first request that fails
// for good ends the batch: what was read is answered, and the users left are
// named, so the caller repeats only those. An unknown user is skipped.
func (s *Server) usersLatest(w http.ResponseWriter, r *http.Request) {
	ids, handles, ok := latestUsers(w, r)
	if !ok {
		return
	}
	users := make([]xapi.UserIdentity, 0, len(ids)+len(handles))
	for _, id := range ids {
		users = append(users, xapi.UserIdentity{ID: id})
	}
	if len(handles) > 0 {
		found, a := s.resolveHandles(r, handles)
		if a.outcome != outcomeDone {
			s.failRead(w, r, a, nil)
			return
		}
		users = append(users, found...)
	}
	tweets := make([]xapi.Tweet, 0, len(users))
	for i, u := range users {
		tw, a := s.latestTweet(r, u.ID)
		switch {
		case a.outcome != outcomeDone && i == 0:
			s.failRead(w, r, a, nil)
			return
		case a.outcome != outcomeDone:
			recordErr(r, a.err)
			writePartial(w, r, tweets, unreadUsers(users[i:]))
			return
		case tw != nil:
			tweets = append(tweets, *tw)
		}
	}
	writeResult(w, r, tweets, "")
}

// latestUsers reads the body of usersLatest and tells the numeric ids from the
// handles by their form, whichever field they came in. It answers 400 itself.
func latestUsers(w http.ResponseWriter, r *http.Request) (ids, handles []string, ok bool) {
	var b lookupBody
	if !readQuery(w, r, &b) {
		return nil, nil, false
	}
	users := append(trimmed(b.IDs), trimmed(b.Handles)...)
	switch {
	case len(users) == 0:
		writeError(w, http.StatusBadRequest, "provide ids or handles")
		return nil, nil, false
	case len(users) > maxLookup:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("ids and handles take at most %d users together", maxLookup))
		return nil, nil, false
	}
	ids, handles = xapi.SplitUsers(users)
	return ids, handles, !refuse(w, checkIDs(ids))
}

// resolveHandles looks all handles up in one UsersByScreenNames request.
func (s *Server) resolveHandles(r *http.Request, handles []string) ([]xapi.UserIdentity, readAttempt) {
	var found []xapi.UserIdentity
	a := s.rotateRead(r, false, "UsersByScreenNames", func(c *xapi.XClient) (any, string, error) {
		var err error
		found, err = c.ResolveHandles(handles)
		return nil, "", err
	})
	return found, a
}

// latestTweet reads the most recent tweet of the user with this id, nil when
// x.com has none. It asks nothing once the caller has closed the connection.
func (s *Server) latestTweet(r *http.Request, id string) (*xapi.Tweet, readAttempt) {
	if err := r.Context().Err(); err != nil {
		return nil, readAttempt{err: err, outcome: outcomeFail}
	}
	var tw *xapi.Tweet
	a := s.rotateRead(r, false, "UserTweets", func(c *xapi.XClient) (any, string, error) {
		var err error
		tw, err = c.LatestTweet(id)
		if errors.Is(err, xapi.ErrNotFound) {
			err = nil
		}
		return nil, "", err
	})
	return tw, a
}

// unreadUsers names the users of a batch that were not read, by handle when it
// is known and by id otherwise. The first one is the user whose read failed; it
// goes last, so a repeat that fails on it again has read the others first.
func unreadUsers(users []xapi.UserIdentity) []string {
	out := make([]string, 0, len(users))
	for _, u := range append(users[1:len(users):len(users)], users[0]) {
		name := u.Username
		if name == "" {
			name = u.ID
		}
		out = append(out, name)
	}
	return out
}
