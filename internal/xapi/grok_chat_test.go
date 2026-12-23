package xapi

import (
	"errors"
	"fmt"
	"testing"
)

const (
	grokOpened = `{"data":{"create_grok_conversation":{"conversation_id":"77"}}}`
	// grokAnswer is a reply in x.com's shape: one JSON object per line, with the
	// answer cut into parts and the model's reasoning marked isThinking.
	grokAnswer = `{"result":{"sender":"ASSISTANT","message":"Let me think","isThinking":true}}
{"result":{"message":"Hello","webResults":[{"url":"https://example.com"}]}}

{"result":{"message":" world"}}
`
	grokQuota = `{"result":{"responseType":"limiter","message":"Upgrade to continue","upsell":{"usageLimit":"25 per 2 hours"}}}`
)

// grokSent is the part of a chat request these tests check.
type grokSent struct {
	ConversationID string `json:"conversationId"`
	SearchResults  bool   `json:"returnSearchResults"`
	Citations      bool   `json:"returnCitations"`
	Responses      []struct {
		Message string `json:"message"`
		Sender  int    `json:"sender"`
	} `json:"responses"`
}

// TestGrokChatOpensAConversation checks a chat without a conversation id opens
// one, sends the whole history to it with each turn's sender (1 the user, 2
// Grok), and answers the parts of the reply joined, without the reasoning.
func TestGrokChatOpensAConversation(t *testing.T) {
	x := &scriptX{replies: map[string][]scriptReply{"CreateGrokConversation": answers(grokOpened), "add_response.json": answers(grokAnswer)}}
	history := []GrokMessage{{"user", "hi"}, {"assistant", "yes?"}, {"user", "greet"}}
	res, err := x.client().GrokChat(history, "", true, false)
	if err != nil {
		t.Fatalf("GrokChat: %v", err)
	}
	if got := x.asked(); got != "CreateGrokConversation add_response.json" {
		t.Fatalf("requests %q, want the conversation opened before the chat", got)
	}
	var sent grokSent
	decodeInto(t, x.bodies[1], &sent)
	checkFields(t, []fieldCheck{
		{"url", x.reqs[1].URL.String(), "https://grok.x.com/2/grok/add_response.json"},
		{"sent conversation", sent.ConversationID, "77"},
		{"sent turns", fmt.Sprint(sent.Responses), "[{hi 1} {yes? 2} {greet 1}]"},
		{"search results", sent.SearchResults, true},
		{"citations", sent.Citations, false},
		{"conversation", res.ConversationID, "77"},
		{"message", res.Message, "Hello world"},
		{"history", fmt.Sprint(res.Messages), "[{user hi} {assistant yes?} {user greet} {assistant Hello world}]"},
		{"web results", len(res.WebResults), 1},
		{"no rate limit", res.RateLimit == nil, true},
	})
}

// TestGrokChatContinuesAConversation checks a chat with a conversation id sends
// to it and opens no other.
func TestGrokChatContinuesAConversation(t *testing.T) {
	x := &scriptX{replies: map[string][]scriptReply{"CreateGrokConversation": answers(grokOpened), "add_response.json": answers(grokAnswer)}}
	res, err := x.client().GrokChat([]GrokMessage{{"user", "hi"}}, "55", false, true)
	if err != nil {
		t.Fatalf("GrokChat: %v", err)
	}
	if got := x.asked(); got != "add_response.json" {
		t.Fatalf("requests %q, want only the chat", got)
	}
	var sent grokSent
	decodeInto(t, x.bodies[0], &sent)
	checkFields(t, []fieldCheck{
		{"sent conversation", sent.ConversationID, "55"},
		{"search results", sent.SearchResults, false},
		{"citations", sent.Citations, true},
		{"conversation", res.ConversationID, "55"},
	})
}

// TestGrokChatReportsTheQuota checks a chat the account's quota stops is told
// apart from an answer, with x.com's text and limit.
func TestGrokChatReportsTheQuota(t *testing.T) {
	x := &scriptX{replies: map[string][]scriptReply{"add_response.json": answers(grokQuota)}}
	res, err := x.client().GrokChat([]GrokMessage{{"user", "hi"}}, "55", false, false)
	if err != nil {
		t.Fatalf("GrokChat: %v", err)
	}
	if res.RateLimit == nil {
		t.Fatalf("response %+v, want a rate limit", res)
	}
	checkFields(t, []fieldCheck{
		{"rate limit", *res.RateLimit, GrokRateLimit{IsRateLimited: true, Message: "Upgrade to continue", UsageLimit: "25 per 2 hours"}},
		{"message", res.Message, "Upgrade to continue"},
	})
}

// TestGrokChatStopsWithoutAConversation checks a failed or empty open is an
// error and sends no message.
func TestGrokChatStopsWithoutAConversation(t *testing.T) {
	for name, reply := range map[string]scriptReply{
		"no id":   {200, `{"data":{"create_grok_conversation":{}}}`},
		"refused": {403, `Forbidden`},
	} {
		x := &scriptX{replies: map[string][]scriptReply{"CreateGrokConversation": {reply}, "add_response.json": answers(grokAnswer)}}
		if res, err := x.client().GrokChat([]GrokMessage{{"user", "hi"}}, "", false, false); err == nil || x.asked() != "CreateGrokConversation" {
			t.Errorf("%s: %+v, %v after %q; want an error and no chat request", name, res, err, x.asked())
		}
	}
}

// TestGrokChatReportsARefusal checks a refused message keeps x.com's status.
func TestGrokChatReportsARefusal(t *testing.T) {
	x := &scriptX{replies: map[string][]scriptReply{"add_response.json": {{429, `Rate limit exceeded`}}}}
	_, err := x.client().GrokChat([]GrokMessage{{"user", "hi"}}, "55", false, false)
	var up *UpstreamError
	if !errors.As(err, &up) || up.Status != 429 {
		t.Errorf("err %v, want an UpstreamError with status 429", err)
	}
}
