package xapi

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// MaxFolderName is the web client's limit on a bookmark folder name: its create
// and edit inputs set maxLength 25, which counts UTF-16 code units, so a
// character outside the Basic Multilingual Plane, such as most emoji, counts
// as 2.
const MaxFolderName = 25

// BookmarkFolder is one of the account's bookmark folders. x.com offers
// folders only to accounts with the feature (X Premium); for any other account
// every folder op fails with error 37 under the Permissions kind.
type BookmarkFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// FolderName returns name without its surrounding white space, or ErrBadInput
// for a name that is not UTF-8, is blank, or is longer than MaxFolderName. The
// web client refuses the same names and sends the trimmed one.
func FolderName(name string) (string, error) {
	if !utf8.ValidString(name) {
		return "", fmt.Errorf("%w: folder name is not valid UTF-8", ErrBadInput)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: folder name is empty", ErrBadInput)
	}
	if n := len(utf16.Encode([]rune(name))); n > MaxFolderName {
		return "", fmt.Errorf("%w: folder name is %d UTF-16 code units; the limit is %d", ErrBadInput, n, MaxFolderName)
	}
	return name, nil
}

// folderID refuses an id x.com cannot parse: it reads folder and tweet ids as
// int64 and answers any other value with a parse error and no data.
func folderID(kind, id string) error {
	if !isDigits(id) {
		return fmt.Errorf("%w: %s id must be numeric, got %q", ErrBadInput, kind, id)
	}
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return fmt.Errorf("%w: %s id %s is out of range", ErrBadInput, kind, id)
	}
	return nil
}

// CreateBookmarkFolder makes a bookmark folder and returns it.
func (c *XClient) CreateBookmarkFolder(name string) (*BookmarkFolder, error) {
	name, err := FolderName(name)
	if err != nil {
		return nil, err
	}
	return c.folderWrite("createBookmarkFolder", "bookmark_collection_create", map[string]any{"name": name})
}

// EditBookmarkFolder renames a bookmark folder and returns it.
func (c *XClient) EditBookmarkFolder(id, name string) (*BookmarkFolder, error) {
	if err := folderID("bookmark folder", id); err != nil {
		return nil, err
	}
	name, err := FolderName(name)
	if err != nil {
		return nil, err
	}
	return c.folderWrite("EditBookmarkFolder", "bookmark_collection_update",
		map[string]any{"bookmark_collection_id": id, "name": name})
}

// folderWrite runs a folder op whose reply carries the folder under data.<key>.
// A reply without the folder's id is a failure, never a silent success.
func (c *XClient) folderWrite(op, key string, vars map[string]any) (*BookmarkFolder, error) {
	payload, err := c.mutate(op, vars)
	if err != nil {
		return nil, err
	}
	f := asMap(dig(payload, "data", key))
	id := asString(f["id"])
	if id == "" {
		return nil, fmt.Errorf("%s: %s", op, responseErr(payload))
	}
	return &BookmarkFolder{ID: id, Name: asString(f["name"])}, nil
}

// DeleteBookmarkFolder deletes a bookmark folder. The tweets in it stay
// bookmarked.
func (c *XClient) DeleteBookmarkFolder(id string) error {
	if err := folderID("bookmark folder", id); err != nil {
		return err
	}
	return c.folderDone("DeleteBookmarkFolder", "bookmark_collection_delete",
		map[string]any{"bookmark_collection_id": id})
}

// AddTweetToBookmarkFolder puts a tweet in a bookmark folder.
func (c *XClient) AddTweetToBookmarkFolder(folder, tweetID string) error {
	vars, err := folderTweetVars(folder, tweetID)
	if err != nil {
		return err
	}
	return c.folderDone("bookmarkTweetToFolder", "bookmark_collection_tweet_put", vars)
}

// RemoveTweetFromBookmarkFolder takes a tweet out of a bookmark folder.
func (c *XClient) RemoveTweetFromBookmarkFolder(folder, tweetID string) error {
	vars, err := folderTweetVars(folder, tweetID)
	if err != nil {
		return err
	}
	return c.folderDone("RemoveTweetFromBookmarkFolder", "bookmark_collection_tweet_delete", vars)
}

// folderTweetVars checks both ids and builds the variables of the two ops that
// move a tweet into or out of a folder.
func folderTweetVars(folder, tweetID string) (map[string]any, error) {
	if err := folderID("bookmark folder", folder); err != nil {
		return nil, err
	}
	if err := folderID("tweet", tweetID); err != nil {
		return nil, err
	}
	return map[string]any{"bookmark_collection_id": folder, "tweet_id": tweetID}, nil
}

// folderDone runs a folder op that answers data.<key>:"Done". The web client
// takes only "Done" as success, and so does this.
func (c *XClient) folderDone(op, key string, vars map[string]any) error {
	payload, err := c.mutate(op, vars)
	if err != nil {
		return err
	}
	if asString(dig(payload, "data", key)) != "Done" {
		return fmt.Errorf("%s: %s", op, responseErr(payload))
	}
	return nil
}
