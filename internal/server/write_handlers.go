package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// maxMediaBytes caps an uploaded media file (x.com's own video limit is ~512 MB).
const maxMediaBytes = 512 << 20

// mediaReadTimeout is how long an authorised upload may take to arrive: the
// largest file in this time needs about 300 KB/s.
const mediaReadTimeout = 30 * time.Minute

// createTweetBody is the JSON body for POST /v1/tweets.
type createTweetBody struct {
	Text     string   `json:"text"`
	ReplyTo  string   `json:"reply_to"`
	QuoteOf  string   `json:"quote_of"`  // tweet id to quote
	MediaIDs []string `json:"media_ids"` // ids from POST /v1/media
	// TaggedUsers are user ids tagged in every attached photo or video: at
	// most 10, each once. x.com drops a user who does not allow tags.
	TaggedUsers []string `json:"tagged_users"`
	// ReplySettings limits who can reply, with the reply_settings values the
	// tweet reads show; empty or "everyone" lets anyone reply.
	ReplySettings string `json:"reply_settings"`
	// Poll attaches a text poll; it needs text and cannot go with media_ids or
	// quote_of.
	Poll *pollBody `json:"poll"`
	// CommunityID posts the tweet in that community; the account must be a
	// member. It cannot go with reply_settings.
	CommunityID string `json:"community_id"`
	// Broadcast also shows a community tweet to the account's followers; it
	// needs community_id.
	Broadcast bool `json:"broadcast"`
}

// pollBody is the poll of a POST /v1/tweets body.
type pollBody struct {
	// Choices are 2 to 4 non-blank labels of at most 25 characters.
	Choices []string `json:"choices"`
	// DurationMinutes is 5 to 10080 (7 days); 0 or absent means 1440 (1 day).
	DurationMinutes int `json:"duration_minutes"`
}

// request turns the body into the xapi tweet request.
func (b createTweetBody) request() xapi.TweetRequest {
	t := xapi.TweetRequest{
		Text: b.Text, ReplyTo: b.ReplyTo, QuoteOf: b.QuoteOf,
		MediaIDs: b.MediaIDs, TaggedUsers: b.TaggedUsers, ReplySettings: b.ReplySettings,
		CommunityID: b.CommunityID, Broadcast: b.Broadcast,
	}
	if b.Poll != nil {
		t.Poll = &xapi.PollRequest{Choices: b.Poll.Choices, DurationMinutes: b.Poll.DurationMinutes}
	}
	return t
}

// checkTweetBody refuses a tweet body before any account is used: one with
// nothing to post, tags without media, or tags, a reply_settings value, a poll
// or community fields x.com's web client would not send.
func checkTweetBody(b createTweetBody) error {
	if b.Text == "" && len(b.MediaIDs) == 0 && b.QuoteOf == "" {
		return errors.New("provide text, media_ids, or quote_of")
	}
	if len(b.TaggedUsers) > 0 && len(b.MediaIDs) == 0 {
		return errors.New("tagged_users needs media_ids")
	}
	return xapi.CheckTweetRequest(b.request())
}

// replySettingsBody is the JSON body for PUT /v1/tweets/{tweetId}/reply-settings.
type replySettingsBody struct {
	// ReplySettings is everyone, following, mentionedUsers, verified,
	// subscribers or MyNetwork, the values the tweet reads show.
	ReplySettings string `json:"reply_settings"`
}

// setReplySettings changes who can reply to one of the account's tweets. An
// unknown value is refused before any account is used, because x.com answers
// it with HTTP 422.
func (s *Server) setReplySettings(w http.ResponseWriter, r *http.Request) {
	var body replySettingsBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if _, err := xapi.ReplyMode(body.ReplySettings); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.actWrite(w, r, "tweetId", "ConversationControlChange", "updated", func(c *xapi.XClient, id string) error {
		return c.SetReplySettings(id, body.ReplySettings)
	})
}

// errWriteForbidden signals a key without can_write -> 403.
var errWriteForbidden = errors.New("write forbidden")

// writeAllowed enforces the write gate and resolves the target account without
// writing a response. Writes need the global enable_writes setting AND a can_write
// key, and a specific account (no rotation), because a write acts as one identity.
// It returns errWritesDisabled, errWriteForbidden, or a pickAccount error.
func (s *Server) writeAllowed(r *http.Request, op string) (store.Account, error) {
	if !s.store.GetSettingBool(store.SettingEnableWrites, false) {
		return store.Account{}, errWritesDisabled
	}
	ri := getReqInfo(r)
	if ri == nil || ri.apiKey == nil || !ri.apiKey.CanWrite {
		return store.Account{}, errWriteForbidden
	}
	acct, _, err := s.pickAccount(r, true, op)
	if err != nil {
		return store.Account{}, err
	}
	setAccount(r, acct.ID)
	return acct, nil
}

// writeGuard is writeAllowed with the v1 error response written on refusal.
func (s *Server) writeGuard(w http.ResponseWriter, r *http.Request, op string) (store.Account, bool) {
	acct, err := s.writeAllowed(r, op)
	switch {
	case err == nil:
		return acct, true
	case errors.Is(err, errWritesDisabled):
		recordErr(r, errWritesDisabled)
		writeError(w, http.StatusForbidden, "writes are disabled (enable them in the admin panel)")
	case errors.Is(err, errWriteForbidden):
		writeError(w, http.StatusForbidden, "this API key is not allowed to write")
	default:
		s.failPick(w, r, err)
	}
	return store.Account{}, false
}

func (s *Server) clientFor(acct store.Account) *xapi.XClient {
	return xapi.NewClientFor(s.sess, toXAPI(acct))
}

// applyWriteEffect reacts to a write's upstream error (writes are pinned, so never
// rotate): a ban disables the account, a rate limit cools it for the op, stale
// features trigger a refresh. It writes no response; the caller writes it.
func (s *Server) applyWriteEffect(id int64, op string, err error) {
	if up := asUpstream(err); up != nil {
		switch classifyUpstream(up, nil) {
		case kindBan:
			s.disableBanned(id, up)
		case kindRateLimit:
			s.pool.Fail(id, lockOp(op, up), rlStatus(up))
		case kindFeaturesStale:
			s.triggerRefresh()
		}
	}
}

// failWrite applies the write side effects and writes the v1 error response.
func (s *Server) failWrite(w http.ResponseWriter, r *http.Request, id int64, op string, err error) {
	s.applyWriteEffect(id, op, err)
	fail(w, r, err)
}

func (s *Server) createTweet(w http.ResponseWriter, r *http.Request) {
	var body createTweetBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := checkTweetBody(body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, ok := s.writeGuard(w, r, "CreateTweet")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	tw, err := cli.PostTweet(body.request())
	s.pool.Observe(acct.ID, "CreateTweet", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "CreateTweet", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": tw})
}

func (s *Server) likeTweet(w http.ResponseWriter, r *http.Request) {
	acct, ok := s.writeGuard(w, r, "FavoriteTweet")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.FavoriteTweet(chi.URLParam(r, "tweetId"))
	s.pool.Observe(acct.ID, "FavoriteTweet", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "FavoriteTweet", err)
		return
	}
	writeData(w, map[string]string{"status": "liked"})
}

// pollVoteBody is the JSON body for POST /v1/tweets/{tweetId}/vote: the 1-based
// number of the poll option to vote for. x.com polls have two to four options.
type pollVoteBody struct {
	Choice int `json:"choice"`
}

// voteTweet votes in the poll attached to a tweet. A choice outside 1..4 is
// refused before any account or upstream call; VotePoll then checks it against
// the poll's real option count.
func (s *Server) voteTweet(w http.ResponseWriter, r *http.Request) {
	var body pollVoteBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Choice < 1 || body.Choice > 4 {
		writeError(w, http.StatusBadRequest, "choice must be the 1-based option number (1 to 4)")
		return
	}
	acct, ok := s.writeGuard(w, r, "PollVote")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	poll, err := cli.VotePoll(chi.URLParam(r, "tweetId"), body.Choice)
	s.pool.Observe(acct.ID, "PollVote", cli.RateLimit())
	if err != nil {
		s.failVote(w, r, acct.ID, err)
		return
	}
	writeData(w, poll)
}

// failVote answers a failed vote. A tweet x.com does not have is a 404 for the
// caller and has no effect on the account; every other error takes the shared
// write failure path.
func (s *Server) failVote(w http.ResponseWriter, r *http.Request, id int64, err error) {
	if errors.Is(err, xapi.ErrTweetNotFound) {
		recordErr(r, err)
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.failWrite(w, r, id, "PollVote", err)
}

func (s *Server) retweet(w http.ResponseWriter, r *http.Request) {
	acct, ok := s.writeGuard(w, r, "CreateRetweet")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	id, err := cli.CreateRetweet(chi.URLParam(r, "tweetId"))
	s.pool.Observe(acct.ID, "CreateRetweet", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "CreateRetweet", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": map[string]string{"retweet_id": id}})
}

// actWrite runs a no-result write action (delete/like/retweet/bookmark) on
// the id in the path value named param, handling the write gate, per-op observe,
// and upstream-error classification uniformly.
func (s *Server) actWrite(w http.ResponseWriter, r *http.Request, param, op, status string, act func(*xapi.XClient, string) error) {
	acct, ok := s.writeGuard(w, r, op)
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := act(cli, chi.URLParam(r, param))
	s.pool.Observe(acct.ID, op, cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, op, err)
		return
	}
	writeData(w, map[string]string{"status": status})
}

// actWriteHandle is actWrite for endpoints keyed on {handle} instead of an id
// (follow/unfollow), passing the handle through to the client method.
func (s *Server) actWriteHandle(w http.ResponseWriter, r *http.Request, op, status string, act func(*xapi.XClient, string) error) {
	acct, ok := s.writeGuard(w, r, op)
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := act(cli, chi.URLParam(r, "handle"))
	s.pool.Observe(acct.ID, op, cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, op, err)
		return
	}
	writeData(w, map[string]string{"status": status})
}

func (s *Server) followUser(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "FollowUser", "followed", (*xapi.XClient).Follow)
}

func (s *Server) unfollowUser(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "UnfollowUser", "unfollowed", (*xapi.XClient).Unfollow)
}

func (s *Server) muteUser(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "MuteUser", "muted", (*xapi.XClient).Mute)
}

func (s *Server) unmuteUser(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "UnmuteUser", "unmuted", (*xapi.XClient).Unmute)
}

func (s *Server) blockUser(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "BlockUser", "blocked", (*xapi.XClient).Block)
}

func (s *Server) unblockUser(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "UnblockUser", "unblocked", (*xapi.XClient).Unblock)
}

func (s *Server) deleteTweet(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "DeleteTweet", "deleted", (*xapi.XClient).DeleteTweet)
}

// hideReply hides a reply to one of the account's tweets (ModerateTweet).
func (s *Server) hideReply(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "ModerateTweet", "hidden", (*xapi.XClient).HideReply)
}

// unhideReply un-hides a previously hidden reply (UnmoderateTweet).
func (s *Server) unhideReply(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "UnmoderateTweet", "unhidden", (*xapi.XClient).UnhideReply)
}

func (s *Server) unlikeTweet(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "UnfavoriteTweet", "unliked", (*xapi.XClient).UnfavoriteTweet)
}

func (s *Server) unretweet(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "DeleteRetweet", "unretweeted", (*xapi.XClient).DeleteRetweet)
}

func (s *Server) createBookmark(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "CreateBookmark", "bookmarked", (*xapi.XClient).CreateBookmark)
}

func (s *Server) deleteBookmark(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "DeleteBookmark", "unbookmarked", (*xapi.XClient).DeleteBookmark)
}

// folderNameBody is the JSON body for POST /v1/me/bookmarks/folders and
// PATCH /v1/me/bookmarks/folders/{folderId}.
type folderNameBody struct {
	Name string `json:"name"` // trimmed; at most 25 UTF-16 code units, not blank
}

// readFolderName decodes the body and checks the folder name before any
// account is used. It writes the 400 itself and reports whether to go on.
func readFolderName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var body folderNameBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return "", false
	}
	name, err := xapi.FolderName(body.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	return name, true
}

func (s *Server) createBookmarkFolder(w http.ResponseWriter, r *http.Request) {
	name, ok := readFolderName(w, r)
	if !ok {
		return
	}
	s.folderWrite(w, r, "createBookmarkFolder", http.StatusCreated, func(c *xapi.XClient) (*xapi.BookmarkFolder, error) {
		return c.CreateBookmarkFolder(name)
	})
}

func (s *Server) editBookmarkFolder(w http.ResponseWriter, r *http.Request) {
	name, ok := readFolderName(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "folderId")
	s.folderWrite(w, r, "EditBookmarkFolder", http.StatusOK, func(c *xapi.XClient) (*xapi.BookmarkFolder, error) {
		return c.EditBookmarkFolder(id, name)
	})
}

// folderWrite runs a folder write that returns the folder, with the write gate,
// per-op observe and upstream-error handling of every write.
func (s *Server) folderWrite(w http.ResponseWriter, r *http.Request, op string, status int, act func(*xapi.XClient) (*xapi.BookmarkFolder, error)) {
	acct, ok := s.writeGuard(w, r, op)
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	f, err := act(cli)
	s.pool.Observe(acct.ID, op, cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, op, err)
		return
	}
	writeJSON(w, status, map[string]any{"data": f})
}

func (s *Server) deleteBookmarkFolder(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "folderId", "DeleteBookmarkFolder", "deleted", (*xapi.XClient).DeleteBookmarkFolder)
}

func (s *Server) addTweetToBookmarkFolder(w http.ResponseWriter, r *http.Request) {
	s.folderTweetWrite(w, r, "bookmarkTweetToFolder", "added", (*xapi.XClient).AddTweetToBookmarkFolder)
}

func (s *Server) removeTweetFromBookmarkFolder(w http.ResponseWriter, r *http.Request) {
	s.folderTweetWrite(w, r, "RemoveTweetFromBookmarkFolder", "removed", (*xapi.XClient).RemoveTweetFromBookmarkFolder)
}

// folderTweetWrite moves the {tweetId} tweet into or out of the {folderId} folder.
// numericID checks the folder id; the tweet id is checked here, both before
// any account is used.
func (s *Server) folderTweetWrite(w http.ResponseWriter, r *http.Request, op, status string, act func(*xapi.XClient, string, string) error) {
	tid := chi.URLParam(r, "tweetId")
	if !validID(tid) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("tweetId must be a numeric id; %q is not one", tid))
		return
	}
	acct, ok := s.writeGuard(w, r, op)
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := act(cli, chi.URLParam(r, "folderId"), tid)
	s.pool.Observe(acct.ID, op, cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, op, err)
		return
	}
	writeData(w, map[string]string{"status": status})
}

func (s *Server) pinTweet(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "PinTweet", "pinned", (*xapi.XClient).PinTweet)
}

func (s *Server) unpinTweet(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "tweetId", "UnpinTweet", "unpinned", (*xapi.XClient).UnpinTweet)
}

// createListBody is the JSON body for POST /v1/lists.
type createListBody struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	IsPrivate   bool   `json:"is_private"`
}

// updateListBody is the JSON body for PATCH /v1/lists/{listId}; nil fields are left
// unchanged.
type updateListBody struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	IsPrivate   *bool   `json:"is_private"`
}

// listMemberBody is the JSON body for POST /v1/lists/{listId}/members.
type listMemberBody struct {
	UserID string `json:"user_id"`
}

func (s *Server) createList(w http.ResponseWriter, r *http.Request) {
	var body createListBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Name == "" {
		writeError(w, http.StatusBadRequest, "provide name")
		return
	}
	acct, ok := s.writeGuard(w, r, "CreateList")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	id, err := cli.CreateList(body.Name, body.Description, body.IsPrivate)
	s.pool.Observe(acct.ID, "CreateList", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "CreateList", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": map[string]string{"id": id}})
}

func (s *Server) deleteList(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "listId", "DeleteList", "deleted", (*xapi.XClient).DeleteList)
}

func (s *Server) updateList(w http.ResponseWriter, r *http.Request) {
	var body updateListBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	acct, ok := s.writeGuard(w, r, "UpdateList")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.UpdateList(chi.URLParam(r, "listId"), body.Name, body.Description, body.IsPrivate)
	s.pool.Observe(acct.ID, "UpdateList", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "UpdateList", err)
		return
	}
	writeData(w, map[string]string{"status": "updated"})
}

func (s *Server) listAddMember(w http.ResponseWriter, r *http.Request) {
	var body listMemberBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if !validID(body.UserID) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("user_id must be a numeric user id; %q is not one", body.UserID))
		return
	}
	acct, ok := s.writeGuard(w, r, "ListAddMember")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.ListAddMember(chi.URLParam(r, "listId"), body.UserID)
	s.pool.Observe(acct.ID, "ListAddMember", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "ListAddMember", err)
		return
	}
	writeData(w, map[string]string{"status": "added"})
}

func (s *Server) listRemoveMember(w http.ResponseWriter, r *http.Request) {
	if uid := chi.URLParam(r, "userId"); !validID(uid) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("userId must be a numeric user id; %q is not one", uid))
		return
	}
	acct, ok := s.writeGuard(w, r, "ListRemoveMember")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.ListRemoveMember(chi.URLParam(r, "listId"), chi.URLParam(r, "userId"))
	s.pool.Observe(acct.ID, "ListRemoveMember", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "ListRemoveMember", err)
		return
	}
	writeData(w, map[string]string{"status": "removed"})
}

func (s *Server) muteList(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "listId", "MuteList", "muted", (*xapi.XClient).MuteList)
}

func (s *Server) deleteConversation(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "conversationId", "DMDeleteConversation", "deleted", (*xapi.XClient).DeleteConversation)
}

// grokChatBody is the JSON body for POST /v1/grok/chat. conversation_id continues
// an existing chat; omit it to start a new one. The flags default to true.
type grokChatBody struct {
	Messages            []xapi.GrokMessage `json:"messages"`
	ConversationID      string             `json:"conversation_id"`
	ReturnSearchResults *bool              `json:"return_search_results"`
	ReturnCitations     *bool              `json:"return_citations"`
}

func (s *Server) grokChat(w http.ResponseWriter, r *http.Request) {
	var body grokChatBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if len(body.Messages) == 0 {
		writeError(w, http.StatusBadRequest, "provide messages")
		return
	}
	acct, ok := s.writeGuard(w, r, "GrokAddResponse")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	res, err := cli.GrokChat(body.Messages, body.ConversationID, boolOr(body.ReturnSearchResults, true), boolOr(body.ReturnCitations, true))
	s.pool.Observe(acct.ID, "GrokAddResponse", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "GrokAddResponse", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

// boolOr returns *p when set, else def.
func boolOr(p *bool, def bool) bool {
	if p != nil {
		return *p
	}
	return def
}

// sendDMBody is the JSON body for POST /v1/dm/conversations/{conversationId}/messages.
type sendDMBody struct {
	Text string `json:"text"`
}

func (s *Server) sendDM(w http.ResponseWriter, r *http.Request) {
	s.postDM(w, r, "conversationId", (*xapi.XClient).SendDirectMessage)
}

// sendUserDM sends a direct message to the user with the numeric id in the path.
func (s *Server) sendUserDM(w http.ResponseWriter, r *http.Request) {
	s.postDM(w, r, "userId", (*xapi.XClient).SendDirectMessageToUser)
}

// postDM reads the {"text"} body, refuses a blank one with 400 before the key
// check, and sends it through send to the id in the path value named param.
func (s *Server) postDM(w http.ResponseWriter, r *http.Request, param string, send func(*xapi.XClient, string, string) (*xapi.DirectMessage, error)) {
	var body sendDMBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Text == "" {
		writeError(w, http.StatusBadRequest, "provide text")
		return
	}
	acct, ok := s.writeGuard(w, r, "DMNew")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	dm, err := send(cli, chi.URLParam(r, param), body.Text)
	s.pool.Observe(acct.ID, "DMNew", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "DMNew", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": dm})
}

// usernameBody is the JSON body for PUT /v1/me/username.
type usernameBody struct {
	Username string `json:"username"`
}

// updateProfileBody is the JSON body for PATCH /v1/me/profile; nil fields
// are left unchanged.
type updateProfileBody struct {
	Name        *string `json:"name"`
	URL         *string `json:"url"`
	Location    *string `json:"location"`
	Description *string `json:"description"`
}

// imageBody / bannerBody carry a base64-encoded image.
type imageBody struct {
	ImageBase64 string `json:"image_base64"`
}
type bannerBody struct {
	BannerBase64 string `json:"banner_base64"`
}

// passwordBody is the JSON body for PUT /v1/me/password.
type passwordBody struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (s *Server) removeFollower(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "RemoveFollower", "removed", (*xapi.XClient).RemoveFollower)
}

func (s *Server) acceptFollowRequest(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "AcceptFollowRequest", "accepted", (*xapi.XClient).AcceptFollowRequest)
}

func (s *Server) denyFollowRequest(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "DenyFollowRequest", "denied", (*xapi.XClient).DenyFollowRequest)
}

func (s *Server) cancelFollowRequest(w http.ResponseWriter, r *http.Request) {
	s.actWriteHandle(w, r, "CancelFollowRequest", "canceled", (*xapi.XClient).CancelFollowRequest)
}

func (s *Server) changeUsername(w http.ResponseWriter, r *http.Request) {
	var body usernameBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Username == "" {
		writeError(w, http.StatusBadRequest, "provide username")
		return
	}
	acct, ok := s.writeGuard(w, r, "ChangeUsername")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.ChangeUsername(body.Username)
	s.pool.Observe(acct.ID, "ChangeUsername", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "ChangeUsername", err)
		return
	}
	writeData(w, map[string]string{"status": "username changed"})
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	var body updateProfileBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	acct, ok := s.writeGuard(w, r, "UpdateProfile")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.UpdateProfile(body.Name, body.URL, body.Location, body.Description)
	s.pool.Observe(acct.ID, "UpdateProfile", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "UpdateProfile", err)
		return
	}
	writeData(w, map[string]string{"status": "profile updated"})
}

func (s *Server) updateProfileImage(w http.ResponseWriter, r *http.Request) {
	var body imageBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.ImageBase64 == "" {
		writeError(w, http.StatusBadRequest, "provide image_base64")
		return
	}
	acct, ok := s.writeGuard(w, r, "UpdateProfileImage")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.UpdateProfileImage(body.ImageBase64)
	s.pool.Observe(acct.ID, "UpdateProfileImage", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "UpdateProfileImage", err)
		return
	}
	writeData(w, map[string]string{"status": "image updated"})
}

func (s *Server) updateProfileBanner(w http.ResponseWriter, r *http.Request) {
	var body bannerBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.BannerBase64 == "" {
		writeError(w, http.StatusBadRequest, "provide banner_base64")
		return
	}
	acct, ok := s.writeGuard(w, r, "UpdateProfileBanner")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.UpdateProfileBanner(body.BannerBase64)
	s.pool.Observe(acct.ID, "UpdateProfileBanner", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "UpdateProfileBanner", err)
		return
	}
	writeData(w, map[string]string{"status": "banner updated"})
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body passwordBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.CurrentPassword == "" || body.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "provide current_password and new_password")
		return
	}
	acct, ok := s.writeGuard(w, r, "ChangePassword")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	err := cli.ChangePassword(body.CurrentPassword, body.NewPassword)
	s.pool.Observe(acct.ID, "ChangePassword", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "ChangePassword", err)
		return
	}
	writeData(w, map[string]string{"status": "password changed; re-capture ct0/auth_token if the session rotated"})
}

func (s *Server) unmuteList(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "listId", "UnmuteList", "unmuted", (*xapi.XClient).UnmuteList)
}

func (s *Server) joinCommunity(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "communityId", "JoinCommunity", "joined", (*xapi.XClient).JoinCommunity)
}

func (s *Server) leaveCommunity(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "communityId", "LeaveCommunity", "left", (*xapi.XClient).LeaveCommunity)
}

func (s *Server) subscribeList(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "listId", "ListSubscribe", "subscribed", (*xapi.XClient).SubscribeList)
}

func (s *Server) unsubscribeList(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "listId", "ListUnsubscribe", "unsubscribed", (*xapi.XClient).UnsubscribeList)
}

// scheduleTweetBody is the JSON body for POST /v1/me/scheduled-tweets.
type scheduleTweetBody struct {
	Text      string `json:"text"`
	ExecuteAt int64  `json:"execute_at"` // unix seconds; when the tweet should post
}

// readUpload reads an uploaded file up to maxMediaBytes and closes it. A failed
// close is returned with any read error, so no part of the upload is lost.
func readUpload(file io.ReadCloser) ([]byte, error) {
	data, readErr := io.ReadAll(io.LimitReader(file, maxMediaBytes))
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}
	return data, nil
}

// uploadMedia uploads a media file (multipart form field "file") and returns its
// media_id, which POST /v1/tweets accepts in media_ids. An "alt_text" field
// sets the media's alt text after the upload.
func (s *Server) uploadMedia(w http.ResponseWriter, r *http.Request) {
	acct, ok := s.writeGuard(w, r, "MediaUpload")
	if !ok {
		return
	}
	if err := http.NewResponseController(w).SetReadDeadline(time.Now().Add(mediaReadTimeout)); err != nil {
		writeError(w, http.StatusInternalServerError, "cannot extend the upload time: "+err.Error())
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing multipart file field 'file'")
		return
	}
	data, err := readUpload(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "cannot read uploaded file")
		return
	}
	alt, err := uploadAltText(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	mediaType := hdr.Header.Get("Content-Type")
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	cli := s.clientFor(acct)
	id, err := cli.UploadMedia(data, mediaType)
	s.pool.Observe(acct.ID, "MediaUpload", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "MediaUpload", err)
		return
	}
	s.answerUpload(w, r, acct, cli, id, alt)
}

// uploadAltText reads the optional "alt_text" field of an upload form. A field
// that is sent must be given once and hold alt text x.com stores.
func uploadAltText(r *http.Request) (string, error) {
	vals, sent := r.MultipartForm.Value["alt_text"]
	if !sent {
		return "", nil
	}
	if len(vals) != 1 {
		return "", fmt.Errorf("give alt_text once, not %d times", len(vals))
	}
	return vals[0], xapi.CheckAltText(vals[0])
}

// answerUpload sets the alt text of the uploaded media when there is one, then
// answers 201 with the media id. A failed alt text write names the media id in
// its error, because the media stays uploaded without alt text.
func (s *Server) answerUpload(w http.ResponseWriter, r *http.Request, acct store.Account, cli *xapi.XClient, id, alt string) {
	out := map[string]string{"media_id": id}
	if alt != "" {
		err := cli.SetAltText(id, alt)
		s.pool.Observe(acct.ID, "MediaMetadata", cli.RateLimit())
		if err != nil {
			s.failWrite(w, r, acct.ID, "MediaMetadata", fmt.Errorf("media %s uploaded without alt text: %w", id, err))
			return
		}
		out["alt_text"] = alt
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": out})
}

// altTextBody is the JSON body for POST /v1/media/{mediaId}/alt-text.
type altTextBody struct {
	Text string `json:"text"` // at most 1000 UTF-16 code units, not blank
}

// setAltText sets the alt text of the uploaded media {mediaId}. The body is checked
// before any account is used.
func (s *Server) setAltText(w http.ResponseWriter, r *http.Request) {
	var body altTextBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := xapi.CheckAltText(body.Text); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, ok := s.writeGuard(w, r, "MediaMetadata")
	if !ok {
		return
	}
	id := chi.URLParam(r, "mediaId")
	cli := s.clientFor(acct)
	err := cli.SetAltText(id, body.Text)
	s.pool.Observe(acct.ID, "MediaMetadata", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "MediaMetadata", err)
		return
	}
	writeData(w, map[string]string{"media_id": id, "alt_text": body.Text})
}

// getScheduled returns the account's scheduled tweets (raw, account-scoped read).
func (s *Server) getScheduled(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "FetchScheduledTweets", func(c *xapi.XClient) (any, string, error) {
		m, err := c.ScheduledTweets()
		return m, "", err
	})
}

// getDrafts serves the account's saved drafts (raw, account-scoped).
func (s *Server) getDrafts(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "FetchDraftTweets", func(c *xapi.XClient) (any, string, error) {
		m, err := c.DraftTweets()
		return m, "", err
	})
}

type draftBody struct {
	Text string `json:"text"`
}

// createDraft saves text as a draft on the account and returns the draft id.
func (s *Server) createDraft(w http.ResponseWriter, r *http.Request) {
	var body draftBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeError(w, http.StatusBadRequest, "missing required field text")
		return
	}
	acct, ok := s.writeGuard(w, r, "CreateDraftTweet")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	id, err := cli.CreateDraftTweet(body.Text)
	s.pool.Observe(acct.ID, "CreateDraftTweet", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "CreateDraftTweet", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": map[string]string{"id": id}})
}

// editDraft replaces the text of a saved draft. A blank text is refused before
// any account is used, because x.com refuses it with error 170.
func (s *Server) editDraft(w http.ResponseWriter, r *http.Request) {
	var body draftBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(body.Text) == "" {
		writeError(w, http.StatusBadRequest, "missing required field text")
		return
	}
	s.actWrite(w, r, "draftId", "EditDraftTweet", "edited", func(c *xapi.XClient, id string) error {
		return c.EditDraftTweet(id, body.Text)
	})
}

// deleteDraft deletes a saved draft by id.
func (s *Server) deleteDraft(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "draftId", "DeleteDraftTweet", "deleted", (*xapi.XClient).DeleteDraftTweet)
}

// scheduleTweet schedules a tweet for a future unix time.
func (s *Server) scheduleTweet(w http.ResponseWriter, r *http.Request) {
	var body scheduleTweetBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := checkSchedule(body, time.Now()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, ok := s.writeGuard(w, r, "CreateScheduledTweet")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	m, err := cli.ScheduleTweet(body.Text, body.ExecuteAt)
	s.pool.Observe(acct.ID, "CreateScheduledTweet", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "CreateScheduledTweet", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": m})
}

// editScheduled replaces the text and send time of a scheduled tweet. x.com
// replaces the whole scheduled tweet, so both are required.
func (s *Server) editScheduled(w http.ResponseWriter, r *http.Request) {
	var body scheduleTweetBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := checkSchedule(body, time.Now()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.actWrite(w, r, "scheduledTweetId", "EditScheduledTweet", "edited", func(c *xapi.XClient, id string) error {
		return c.EditScheduledTweet(id, body.Text, body.ExecuteAt)
	})
}

// checkSchedule refuses a scheduled tweet body before any account is used:
// blank text, which x.com refuses with error 170, and a send time that is not
// after now, which it refuses with error 273.
func checkSchedule(b scheduleTweetBody, now time.Time) error {
	if strings.TrimSpace(b.Text) == "" {
		return errors.New("missing required field text")
	}
	if b.ExecuteAt <= now.Unix() {
		return errors.New("execute_at must be a future time in unix seconds")
	}
	return nil
}

// deleteScheduled cancels a scheduled tweet by id.
func (s *Server) deleteScheduled(w http.ResponseWriter, r *http.Request) {
	s.actWrite(w, r, "scheduledTweetId", "DeleteScheduledTweet", "unscheduled", (*xapi.XClient).DeleteScheduledTweet)
}

// createNoteBody is the JSON body for POST /v1/tweets/long. CreateNoteTweet takes
// only the text and a reply target, so the body lists no media or quote field.
type createNoteBody struct {
	Text    string `json:"text"`
	ReplyTo string `json:"reply_to"`
}

// createNote posts a long-form (note) tweet from a {text, reply_to} body.
func (s *Server) createNote(w http.ResponseWriter, r *http.Request) {
	var body createNoteBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Text == "" {
		writeError(w, http.StatusBadRequest, "missing required field text")
		return
	}
	acct, ok := s.writeGuard(w, r, "CreateNoteTweet")
	if !ok {
		return
	}
	cli := s.clientFor(acct)
	tw, err := cli.CreateNoteTweet(body.Text, body.ReplyTo)
	s.pool.Observe(acct.ID, "CreateNoteTweet", cli.RateLimit())
	if err != nil {
		s.failWrite(w, r, acct.ID, "CreateNoteTweet", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": tw})
}
