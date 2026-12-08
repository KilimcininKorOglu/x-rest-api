package xapi

import "testing"

// grokBlock is the Grok translation block measured live on tweet reads
// (grok_translated_post_with_availability) with the given is_available and
// data members.
func grokBlock(avail, data string) string {
	if data == "" {
		return `{"is_available":` + avail + `}`
	}
	return `{"is_available":` + avail + `,"data":{` + data + `}}`
}

// grokData is the data member of a filled block: x.com sends the translation
// with its source and destination languages, the preview of a long post and the
// entity lists.
const grokData = `"associated_data":{},"destination_language":"en",` +
	`"entities":{"hashtags":[],"symbols":[],"urls":[],"user_mentions":[]},` +
	`"preview_translation":"Hello","source_language":"es","translation":"Hello world"`

// grokText renders a parsed translation for checkFields.
func grokText(g *GrokTranslation) string {
	if g == nil {
		return "nil"
	}
	return g.Text + "|" + g.SourceLanguage + "|" + g.DestinationLanguage
}

// TestParseTweetGrokTranslation checks the tweet's Grok translation is read
// from the tweet node only when is_available is the boolean true and the
// translation is a non-empty string, and that the full translation wins over
// the preview.
func TestParseTweetGrokTranslation(t *testing.T) {
	const head = `{"__typename":"Tweet","rest_id":"1001","legacy":{"id_str":"1001","full_text":"hola mundo"`
	cases := []struct {
		name, legacy, node, want string
	}{
		{"available", ``, grokBlock("true", grokData), "Hello world|es|en"},
		{"not available", ``, grokBlock("false", ""), "nil"},
		{"false with data", ``, grokBlock("false", grokData), "nil"},
		{"string true", ``, grokBlock(`"true"`, grokData), "nil"},
		{"no data", ``, grokBlock("true", ""), "nil"},
		{"empty text", ``, grokBlock("true", `"source_language":"es","translation":""`), "nil"},
		{"number text", ``, grokBlock("true", `"source_language":"es","translation":7`), "nil"},
		{"under legacy", `,"grok_translated_post_with_availability":` + grokBlock("true", grokData), `{}`, "nil"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			raw := head + c.legacy + `},"grok_translated_post_with_availability":` + c.node + `}`
			tw := parseTweet(tweetResult(t, raw))
			if tw == nil {
				t.Fatal("parseTweet returned nil")
			}
			checkFields(t, []fieldCheck{{"GrokTranslation", grokText(tw.GrokTranslation), c.want}})
		})
	}
}

// TestParseTweetGrokTranslationNested checks a quoted tweet keeps its own
// translation, not the one of the tweet that quotes it.
func TestParseTweetGrokTranslationNested(t *testing.T) {
	raw := `{"__typename":"Tweet","rest_id":"2001","legacy":{"id_str":"2001","full_text":"mira"},` +
		`"grok_translated_post_with_availability":` + grokBlock("true", grokData) + `,
	  "quoted_status_result":{"result":{"__typename":"Tweet","rest_id":"2003",
	    "legacy":{"id_str":"2003","full_text":"bonjour"},"grok_translated_post_with_availability":` +
		grokBlock("true", `"source_language":"fr","destination_language":"en","translation":"good day"`) + `}}}`
	tw := parseTweet(tweetResult(t, raw))
	if tw == nil || tw.Quoted == nil {
		t.Fatalf("parseTweet = %+v; want a tweet with a quoted tweet", tw)
	}
	checkFields(t, []fieldCheck{
		{"GrokTranslation", grokText(tw.GrokTranslation), "Hello world|es|en"},
		{"Quoted.GrokTranslation", grokText(tw.Quoted.GrokTranslation), "good day|fr|en"},
	})
}

// TestParseTweetCommunityNoteTranslation checks the Grok translation of a shown
// community note is read from birdwatch_pivot.note, while community_note keeps
// the note in its own language, and that the tweet's translation block does not
// fill it.
func TestParseTweetCommunityNoteTranslation(t *testing.T) {
	const noteData = `"destination_language":"en","rich_text_entities":[],"source_language":"fr",` +
		`"translation":"The claim is wrong.","translation_available":true`
	pivot := func(block string) string {
		return `,"birdwatch_pivot":{"subtitle":{"text":"L'affirmation est fausse."},"note":{"rest_id":"9",` +
			`"grok_translated_community_note_with_availability":` + block + `}}`
	}
	const head = `{"__typename":"Tweet","rest_id":"3001","legacy":{"id_str":"3001","full_text":"texte"}`
	cases := []struct {
		name, extra, want string
	}{
		{"available", pivot(grokBlock("true", noteData)), "The claim is wrong.|fr|en"},
		{"not available", pivot(grokBlock("false", "")), "nil"},
		{"tweet block only", `,"grok_translated_post_with_availability":` + grokBlock("true", grokData), "nil"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tw := parseTweet(tweetResult(t, head+c.extra+`}`))
			if tw == nil {
				t.Fatal("parseTweet returned nil")
			}
			checkFields(t, []fieldCheck{{"CommunityNoteTranslation", grokText(tw.CommunityNoteTranslation), c.want}})
		})
	}
}
