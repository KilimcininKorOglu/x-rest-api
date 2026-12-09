package server

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// communityNote returns one Community Note by id. An id x.com has no note under
// is a 404; its raw reply stays x.com's 200.
func (s *Server) communityNote(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "BirdwatchFetchOneNote", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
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
		if rawParam(r) {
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
		if rawParam(r) {
			return rawByVars(c, "BirdwatchFetchContributorNotesSlice", map[string]any{"alias": alias}, cursorParam(r), countParam(r))
		}
		return asRead(c.ContributorNotes(alias, countParam(r), cursorParam(r)))
	})
}

// notesTimeline returns the tweets on the Community Notes home page.
func (s *Server) notesTimeline(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "BirdwatchFetchGlobalTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "BirdwatchFetchGlobalTimeline", map[string]any{}, "", 0)
		}
		t, err := c.NotesTimeline()
		return t, "", err
	})
}

// notesPublicData returns the links of the latest Community Notes data files.
func (s *Server) notesPublicData(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "BirdwatchFetchPublicData", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "BirdwatchFetchPublicData", map[string]any{}, "", 0)
		}
		d, err := c.NotesPublicData()
		return d, "", err
	})
}
