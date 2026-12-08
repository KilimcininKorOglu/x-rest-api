package xapi

import "testing"

// promotedModuleFixture keeps the shape of a captured TweetDetail reply in which
// x.com put ads inside a module of replies: the mark is promotedMetadata on the
// itemContent, with the advertiser under advertiser_results.result.core. It holds
// an organic reply, a plain ad, an ad whose result is wrapped in
// TweetWithVisibilityResults, and an item with an empty promotedMetadata.
const promotedModuleFixture = `{"data":{"threaded_conversation_with_injections_v2":{"instructions":[
 {"type":"TimelineAddEntries","entries":[
  {"entryId":"conversationthread-1","content":{"entryType":"TimelineTimelineModule","items":[
   {"entryId":"conversationthread-1-tweet-10","item":{"itemContent":{"itemType":"TimelineTweet","__typename":"TimelineTweet",
    "tweet_results":{"result":{"__typename":"Tweet","rest_id":"10",
     "core":{"user_results":{"result":{"legacy":{"screen_name":"alice","name":"Alice"}}}},
     "legacy":{"full_text":"an organic reply"}}}}}},
   {"entryId":"conversationthread-1-tweet-11","item":{"itemContent":{"itemType":"TimelineTweet","__typename":"TimelineTweet","tweetDisplayType":"Tweet",
    "promotedMetadata":{"advertiser_results":{"result":{"__typename":"User","core":{"screen_name":"acmebrand"}}},"impressionId":"imp-1"},
    "tweet_results":{"result":{"__typename":"Tweet","rest_id":"11",
     "core":{"user_results":{"result":{"legacy":{"screen_name":"acmebrand","name":"Acme"}}}},
     "legacy":{"full_text":"buy the widget"}}}}}},
   {"entryId":"conversationthread-1-tweet-12","item":{"itemContent":{"itemType":"TimelineTweet","__typename":"TimelineTweet","tweetDisplayType":"Tweet",
    "promotedMetadata":{"advertiser_results":{"result":{"__typename":"User","core":{"screen_name":"examplestore"}}},"impressionId":"imp-2"},
    "tweet_results":{"result":{"__typename":"TweetWithVisibilityResults","tweet":{"__typename":"Tweet","rest_id":"12",
     "core":{"user_results":{"result":{"legacy":{"screen_name":"examplestore","name":"Example Store"}}}},
     "legacy":{"full_text":"a wrapped ad"}}}}}}},
   {"entryId":"conversationthread-1-tweet-13","item":{"itemContent":{"itemType":"TimelineTweet","__typename":"TimelineTweet",
    "promotedMetadata":{},
    "tweet_results":{"result":{"__typename":"Tweet","rest_id":"13",
     "core":{"user_results":{"result":{"legacy":{"screen_name":"bob","name":"Bob"}}}},
     "legacy":{"full_text":"an empty mark"}}}}}}
  ]}}
 ]}
]}}}`

// TestTimelineMarksPromotedTweets checks an ad stays in the list with promoted and
// its advertiser's handle, a wrapped ad is marked too, and an organic tweet or an
// empty promotedMetadata carries no mark.
func TestTimelineMarksPromotedTweets(t *testing.T) {
	tweets, _ := parseTimelineTweets(decode(t, promotedModuleFixture))
	if len(tweets) != 4 {
		t.Fatalf("got %d tweets, want all 4 (ads stay in the list)", len(tweets))
	}
	checkFields(t, []fieldCheck{
		{"organic RestID", tweets[0].RestID, "10"},
		{"organic Promoted", tweets[0].Promoted, false},
		{"organic Advertiser", tweets[0].AdvertiserScreenName, ""},
		{"ad RestID", tweets[1].RestID, "11"},
		{"ad Promoted", tweets[1].Promoted, true},
		{"ad Advertiser", tweets[1].AdvertiserScreenName, "acmebrand"},
		{"wrapped ad RestID", tweets[2].RestID, "12"},
		{"wrapped ad Promoted", tweets[2].Promoted, true},
		{"wrapped ad Advertiser", tweets[2].AdvertiserScreenName, "examplestore"},
		{"empty mark RestID", tweets[3].RestID, "13"},
		{"empty mark Promoted", tweets[3].Promoted, false},
	})
}
