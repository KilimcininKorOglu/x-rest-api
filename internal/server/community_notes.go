package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// createCommunityNote writes a Community Note. The body is checked before an
// account is picked; x.com's refusal of an account that is no contributor is a
// 403.
func (s *Server) createCommunityNote(w http.ResponseWriter, r *http.Request) {
	var body xapi.NoteInput
	if err := decodeNoteBody(r, &body, func() (string, error) { return body.TweetID, body.Validate() }); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.noteWrite(w, r, "BirdwatchCreateNote", http.StatusCreated, func(c *xapi.XClient) (any, error) {
		return c.CreateCommunityNote(body)
	})
}

// rateCommunityNote rates the Community Note {noteId}.
func (s *Server) rateCommunityNote(w http.ResponseWriter, r *http.Request) {
	var body xapi.RatingInput
	if err := decodeNoteBody(r, &body, func() (string, error) { return body.TweetID, body.Validate() }); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	id := chi.URLParam(r, "noteId")
	s.noteWrite(w, r, "BirdwatchCreateRating", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return c.RateCommunityNote(id, body)
	})
}

// deleteCommunityNote deletes the Community Note {noteId}.
func (s *Server) deleteCommunityNote(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "noteId")
	s.noteWrite(w, r, "BirdwatchDeleteNote", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return map[string]string{"status": "deleted"}, c.DeleteCommunityNote(id)
	})
}

// deleteCommunityNoteRating deletes the account's rating of the Community Note
// {noteId}.
func (s *Server) deleteCommunityNoteRating(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "noteId")
	s.noteWrite(w, r, "BirdwatchDeleteRating", http.StatusOK, func(c *xapi.XClient) (any, error) {
		return map[string]string{"status": "rating deleted"}, c.DeleteCommunityNoteRating(id)
	})
}

// decodeNoteBody decodes a note write body into out, then checks it through
// check, which reads the decoded body and returns its tweet id and the result
// of its Validate.
func decodeNoteBody(r *http.Request, out any, check func() (string, error)) error {
	if err := json.NewDecoder(r.Body).Decode(out); err != nil {
		return errors.New("invalid JSON body")
	}
	tweetID, err := check()
	if !validID(tweetID) {
		return fmt.Errorf("tweet_id must be a numeric id; %q is not one", tweetID)
	}
	return err
}

// noteWrite runs one Community Notes write as the pinned account and writes its
// answer: data with status on success, the mapped error otherwise.
func (s *Server) noteWrite(w http.ResponseWriter, r *http.Request, op string, status int, do func(*xapi.XClient) (any, error)) {
	acct, ok := s.writeGuard(w, r, op)
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	res, err := do(cli)
	s.pool.Observe(acct.ID, op, cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, op, err)
		return
	}
	writeJSON(w, status, map[string]any{"data": res})
}

// communityNote returns one Community Note by id. An id x.com has no note under
// is a 404; its raw reply stays x.com's 200.
func (s *Server) communityNote(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "noteId")
	s.serveRead(w, r, false, "BirdwatchFetchOneNote", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BirdwatchFetchOneNote", map[string]any{"note_id": id}, "", 0)
		}
		n, err := c.CommunityNote(id)
		if err == nil && n == nil {
			return nil, "", errNotFound
		}
		return n, "", err
	})
}

// noteContributor returns a Community Notes contributor's profile by alias. An
// alias x.com has no contributor under is a 404; its raw reply stays x.com's 200.
func (s *Server) noteContributor(w http.ResponseWriter, r *http.Request) {
	alias := chi.URLParam(r, "alias")
	s.serveRead(w, r, false, "BirdwatchFetchBirdwatchProfile", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BirdwatchFetchBirdwatchProfile", map[string]any{"alias": alias}, "", 0)
		}
		p, err := c.NoteContributor(alias)
		if err == nil && p == nil {
			return nil, "", errNotFound
		}
		return p, "", err
	})
}

// contributorNotes lists the notes a contributor wrote.
func (s *Server) contributorNotes(w http.ResponseWriter, r *http.Request) {
	alias := chi.URLParam(r, "alias")
	s.serveRead(w, r, false, "BirdwatchFetchContributorNotesSlice", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BirdwatchFetchContributorNotesSlice", map[string]any{"alias": alias}, cursorParam(r), countParam(r))
		}
		return asRead(c.ContributorNotes(alias, countParam(r), cursorParam(r)))
	})
}

// notesTimeline returns the tweets on the Community Notes home page.
func (s *Server) notesTimeline(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "BirdwatchFetchGlobalTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BirdwatchFetchGlobalTimeline", map[string]any{}, "", 0)
		}
		t, err := c.NotesTimeline()
		return t, "", err
	})
}

// notesPublicData returns the links of the latest Community Notes data files.
func (s *Server) notesPublicData(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "BirdwatchFetchPublicData", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BirdwatchFetchPublicData", map[string]any{}, "", 0)
		}
		d, err := c.NotesPublicData()
		return d, "", err
	})
}
