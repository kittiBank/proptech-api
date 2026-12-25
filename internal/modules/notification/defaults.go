package notification

import "github.com/kittiBank/proptech-api/internal/platform/config"

// Defaults turns the env config into the default matrix.
func Defaults(c config.Notification) Matrix {
	channels := func(names []string) Channels {
		var out Channels
		for _, n := range names {
			switch Channel(n) {
			case ChannelEmail:
				out.Email = true
			case ChannelLine:
				out.Line = true
			case ChannelWeb:
				out.Web = true
			}
		}
		return out
	}
	return Matrix{
		TopicSavedSearch: channels(c.SavedSearch), TopicPriceDrop: channels(c.PriceDrop), TopicMessage: channels(c.Message),
		TopicListingClosed: channels(c.ListingClosed), TopicNewProject: channels(c.NewProject),
	}
}
