package server

import (
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/openapi"
	"x-rest-api/internal/xapi"
)

// oembedParams documents GET /v1/tweets/{id}/oembed.
var oembedParams = []openapi.Param{
	{Name: "theme", In: "query", Type: "string", Desc: "light or dark."},
	{Name: "lang", In: "query", Type: "string", Desc: "Language code of the widget, such as en, tr or zh-cn. x.com shows the date in English for a code it does not know."},
	{Name: "align", In: "query", Type: "string", Desc: "left, right, center or none."},
	{Name: "maxwidth", In: "query", Type: "integer", Desc: "Width in pixels, 220 to 550 (default 550)."},
	{Name: "dnt", In: "query", Type: "boolean", Desc: "true or 1 sets data-dnt=\"true\": the widget does not personalize content or ads."},
	{Name: "hide_media", In: "query", Type: "boolean", Desc: "true or 1 sets data-cards=\"hidden\": the widget shows no photo, video or link card."},
	{Name: "hide_thread", In: "query", Type: "boolean", Desc: "true or 1 sets data-conversation=\"none\": the widget does not show the parent tweet of a reply."},
	{Name: "omit_script", In: "query", Type: "boolean", Desc: "true or 1 leaves the widgets.js script tag out of html."},
}

// tweetOEmbed serves x.com's embed HTML for one tweet. It uses no account, so
// it never rotates, locks or disables one.
func (s *Server) tweetOEmbed(w http.ResponseWriter, r *http.Request) {
	o, err := oembedOptions(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	e, err := s.sess.TweetOEmbed(chi.URLParam(r, "id"), o)
	if err != nil {
		fail(w, r, err)
		return
	}
	writeResult(w, r, e, "")
}

// oembedFlagValues are the values an oEmbed flag takes, the same set ?raw= takes.
var oembedFlagValues = map[string]bool{"true": true, "1": true, "false": false, "0": false}

// oembedOptions reads the oEmbed query. A flag that is not true, 1, false or 0
// is ErrBadInput; the other values are checked by xapi.
func oembedOptions(r *http.Request) (xapi.OEmbedOptions, error) {
	q := r.URL.Query()
	o := xapi.OEmbedOptions{Theme: q.Get("theme"), Lang: q.Get("lang"), Align: q.Get("align"), MaxWidth: q.Get("maxwidth")}
	flags := []struct {
		name string
		to   *bool
	}{{"dnt", &o.DNT}, {"hide_media", &o.HideMedia}, {"hide_thread", &o.HideThread}, {"omit_script", &o.OmitScript}}
	for _, f := range flags {
		v := q.Get(f.name)
		if v == "" {
			continue
		}
		b, ok := oembedFlagValues[v]
		if !ok {
			return o, fmt.Errorf("%s must be true, 1, false or 0; %q is none of them: %w", f.name, v, xapi.ErrBadInput)
		}
		*f.to = b
	}
	return o, nil
}
