package xapi

import (
	"fmt"
	"strconv"
)

// Topic is an x.com topic as TopicByRestId returns it. Following and
// NotInterested are the state of the account that read the topic.
type Topic struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	IconURL       string `json:"icon_url,omitempty"`
	Following     bool   `json:"following"`
	NotInterested bool   `json:"not_interested"`
}

// CheckTopicID refuses a topic id x.com cannot read: anything but a run of
// digits that fits an int64. x.com answers such an id with errors and no data.
func CheckTopicID(id string) error {
	if !isDigits(id) {
		return fmt.Errorf("%w: topic id must be numeric, got %q", ErrBadInput, id)
	}
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return fmt.Errorf("%w: topic id %s is out of range", ErrBadInput, id)
	}
	return nil
}

// TopicInfo returns a topic's name, description, icon and the reading account's
// follow state. x.com answers an unknown id with an empty topic, so TopicInfo
// returns nil and no error for one.
func (c *XClient) TopicInfo(id string) (*Topic, error) {
	if err := CheckTopicID(id); err != nil {
		return nil, err
	}
	payload, err := c.call("TopicByRestId", map[string]any{"topicId": id})
	if err != nil {
		return nil, err
	}
	m := asMap(dig(payload, "data", "topic"))
	if m == nil {
		return nil, replyErrorf("TopicInfo: %s", responseErr(payload))
	}
	return parseTopic(m), nil
}

// parseTopic maps the data.topic object; an empty topic_id marks an unknown
// topic and gives nil.
func parseTopic(m map[string]any) *Topic {
	id := asString(m["topic_id"])
	if id == "" {
		return nil
	}
	return &Topic{
		ID:            id,
		Name:          asString(m["name"]),
		Description:   asString(m["description"]),
		IconURL:       asString(m["icon_url"]),
		Following:     asBool(m["following"]),
		NotInterested: asBool(m["not_interested"]),
	}
}
