package notification

// Topic is something users can be notified about (FE NotificationTopic).
type Topic string

// Topics.
const (
	TopicSavedSearch   Topic = "saved_search"
	TopicPriceDrop     Topic = "price_drop"
	TopicMessage       Topic = "message"
	TopicListingClosed Topic = "listing_closed"
	TopicNewProject    Topic = "new_project"
)

// Valid reports whether t is a known topic.
func (t Topic) Valid() bool {
	switch t {
	case TopicSavedSearch, TopicPriceDrop, TopicMessage, TopicListingClosed, TopicNewProject:
		return true
	}
	return false
}

// Channel is how a notification goes out (FE NotificationChannel).
type Channel string

// Channels.
const (
	ChannelEmail Channel = "email"
	ChannelLine  Channel = "line"
	ChannelWeb   Channel = "web"
)

// Valid reports whether c is a known channel.
func (c Channel) Valid() bool { return c == ChannelEmail || c == ChannelLine || c == ChannelWeb }
