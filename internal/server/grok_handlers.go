package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// Grok translation routes. All three share the GrokTranslation op, so a rate
// limit on Grok translation never cools down the Google translation op
// (TranslateTweet), or the reverse. A target x.com cannot find comes back as
// x.com's own error (500 code 131), as the route docs say.

// langParam reads ?lang= trimmed and lowercased.
func langParam(r *http.Request) string {
	return strings.ToLower(strings.TrimSpace(r.URL.Query().Get("lang")))
}

// grokLang returns the Grok target language, English when lang is empty, and
// writes a 400 when it is not one of x.com's languages.
func grokLang(w http.ResponseWriter, lang string) (string, bool) {
	if lang == "" {
		lang = "en"
	}
	if !xapi.ValidGrokLang(lang) {
		writeError(w, http.StatusBadRequest, "lang must be one of x.com's languages such as de, ja or zh-cn")
		return "", false
	}
	return lang, true
}

// grokTweetTranslation serves /v1/tweets/{id}/translation?source=grok.
func (s *Server) grokTweetTranslation(w http.ResponseWriter, r *http.Request, id, lang string) {
	lang, ok := grokLang(w, lang)
	if !ok {
		return
	}
	s.serveRead(w, r, false, "GrokTranslation", func(c *xapi.XClient) (any, string, error) {
		t, err := c.GrokTranslateTweet(id, lang)
		return t, "", err
	})
}

// userTranslation serves /v1/users/{handle}/translation: Grok's translation of
// the profile description. The handle is resolved first, so an unknown user is
// a 404 and no translation request is sent for it.
func (s *Server) userTranslation(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	lang, ok := grokLang(w, langParam(r))
	if !ok {
		return
	}
	s.serveRead(w, r, false, "GrokTranslation", func(c *xapi.XClient) (any, string, error) {
		u, err := lookupUser(c, handle)
		if err != nil {
			return nil, "", err
		}
		if u == nil {
			return nil, "", errNotFound
		}
		t, err := c.GrokTranslateBio(u, lang)
		return t, "", bioTranslationErr(err)
	})
}

// tweetNoteTranslation serves /v1/tweets/{id}/note-translation: Grok's English
// translation of the community note the tweet shows.
func (s *Server) tweetNoteTranslation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !allDigits(id) {
		writeError(w, http.StatusBadRequest, "tweet id must be numeric")
		return
	}
	s.serveRead(w, r, false, "GrokTranslation", func(c *xapi.XClient) (any, string, error) {
		t, err := c.GrokTranslateNote(id)
		return t, "", noteTranslationErr(err)
	})
}

// bioTranslationErr maps a profile without a description to a 404 that says
// so; no translation request was sent for it.
func bioTranslationErr(err error) error {
	if errors.Is(err, xapi.ErrNoDescription) {
		return notFoundError{xapi.ErrNoDescription.Error()}
	}
	return err
}

// noteTranslationErr maps a missing tweet and a tweet without a shown note to
// a 404, so neither cools an account down.
func noteTranslationErr(err error) error {
	switch {
	case errors.Is(err, xapi.ErrTweetNotFound):
		return errNotFound
	case errors.Is(err, xapi.ErrNoShownNote):
		return notFoundError{xapi.ErrNoShownNote.Error()}
	}
	return err
}
