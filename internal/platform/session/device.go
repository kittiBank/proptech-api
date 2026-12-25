package session

import "strings"

// uaName maps a User-Agent marker to the name users know. The first match wins, so browsers that
// also claim to be Chrome or Safari come first.
type uaName struct{ marker, name string }

var (
	uaSystems = []uaName{
		{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"},
		{"Macintosh", "Mac"}, {"CrOS", "Chromebook"}, {"Linux", "Linux"},
	}
	uaBrowsers = []uaName{
		{"Line/", "LINE"}, {"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser/", "Samsung Internet"},
		{"FxiOS/", "Firefox"}, {"Firefox/", "Firefox"}, {"CriOS/", "Chrome"}, {"Chrome/", "Chrome"}, {"Safari/", "Safari"},
	}
)

// DeviceName turns a User-Agent into a short name for the "signed-in devices" list, e.g.
// "Mac, Chrome", or "" when it recognises nothing. Only this name is stored, not the User-Agent.
func DeviceName(userAgent string) string {
	var parts []string
	for _, list := range [][]uaName{uaSystems, uaBrowsers} {
		for _, n := range list {
			if strings.Contains(userAgent, n.marker) {
				parts = append(parts, n.name)
				break
			}
		}
	}
	return strings.Join(parts, ", ")
}
