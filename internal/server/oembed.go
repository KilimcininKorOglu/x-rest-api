package server

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// oembedBody is the JSON body of POST /v1/tweets/{tweetId}/oembed. Every field is
// optional, so an empty body takes x.com's defaults.
type oembedBody struct {
	Theme      string `json:"theme" doc:"light or dark."`
	Lang       string `json:"lang" doc:"Language code of the widget, such as en, tr or zh-cn. x.com shows the date in English for a code it does not know."`
	Align      string `json:"align" doc:"left, right, center or none."`
	MaxWidth   *int   `json:"maxwidth" doc:"Width in pixels, 220 to 550 (default 550)."`
	DNT        bool   `json:"dnt" doc:"true sets data-dnt=\"true\": the widget does not personalize content or ads."`
	HideMedia  bool   `json:"hide_media" doc:"true sets data-cards=\"hidden\": the widget shows no photo, video or link card."`
	HideThread bool   `json:"hide_thread" doc:"true sets data-conversation=\"none\": the widget does not show the parent tweet of a reply."`
	OmitScript bool   `json:"omit_script" doc:"true leaves the widgets.js script tag out of html."`
}

// options maps the body onto xapi.OEmbedOptions, whose check refuses a theme,
// align, lang or maxwidth x.com would silently ignore.
func (b oembedBody) options() xapi.OEmbedOptions {
	o := xapi.OEmbedOptions{
		Theme: b.Theme, Lang: b.Lang, Align: b.Align,
		DNT: b.DNT, HideMedia: b.HideMedia, HideThread: b.HideThread, OmitScript: b.OmitScript,
	}
	if b.MaxWidth != nil {
		o.MaxWidth = strconv.Itoa(*b.MaxWidth)
	}
	return o
}

// tweetOEmbed serves x.com's embed HTML for one tweet. It uses no account, so
// it never rotates, locks or disables one.
func (s *Server) tweetOEmbed(w http.ResponseWriter, r *http.Request) {
	var b oembedBody
	if !readQuery(w, r, &b) {
		return
	}
	e, err := s.sess.TweetOEmbed(chi.URLParam(r, "tweetId"), b.options())
	if err != nil {
		s.metrics.upstreamError("OEmbed", err)
		fail(w, r, err)
		return
	}
	writeResult(w, r, e, "")
}
