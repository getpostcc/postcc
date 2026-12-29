package providerlimits

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Limits of the networks that connect through one registered OAuth app:
// Tumblr, Twitch, Kick, Whop and Dribbble. Read from the providers' own
// documentation on 2026-12-28.

const (
	// Tumblr, Neue Post Format:
	// https://github.com/tumblr/docs/blob/master/npf-spec.md
	TumblrBlockTextLimit = 4096
	TumblrMaxBlocks      = 1000
	TumblrMaxInlineLinks = 100
	TumblrMaxImages      = 30
	TumblrMaxAltText     = 4096
	// https://github.com/tumblr/docs/blob/master/api.md
	TumblrImageMaxBytes           = 10 * 1024 * 1024
	TumblrVideoMaxBytes           = 500 * 1024 * 1024
	TumblrVideoMaxDurationSeconds = 10 * 60
	// TumblrTextLimit is our own bound; Tumblr only limits a block.
	TumblrTextLimit = 50000

	// https://dev.twitch.tv/docs/api/reference/#send-chat-message
	TwitchTextLimit = 500
	// https://dev.twitch.tv/docs/api/reference/#modify-channel-information
	TwitchStreamTitleLimit = 140

	// https://docs.kick.com/apis/chat: at most 500 grapheme clusters and at
	// most 2,048 bytes of UTF-8.
	KickTextLimit = 500
	KickTextBytes = 2048

	// https://docs.whop.com/api-reference/messages/create-message.md
	WhopChatTextLimit = 5000
	// Whop documents no limit for a forum post, its pictures or their size.
	// These are our own bounds.
	WhopTextLimit     = 20000
	WhopMaxImages     = 10
	WhopImageMaxBytes = 10 * 1024 * 1024

	// https://developer.dribbble.com/v2/shots/
	DribbbleMaxTags       = 12
	DribbbleImageMaxBytes = 8 * 1024 * 1024
	// DribbbleMaxTitle is not documented; the API answers "is too long
	// (maximum is 64 characters)".
	DribbbleMaxTitle = 64
	// Dribbble documents no limit for the description. This is our own bound.
	DribbbleTextLimit = 10000
	// DribbbleMaxPixels is our own bound. A larger picture is scaled down in
	// memory, where each pixel takes four bytes or more.
	DribbbleMaxPixels = 20_000_000
)

// DribbbleExactSize reports one of the two sizes Dribbble takes.
func DribbbleExactSize(width, height int) bool {
	return (width == 800 && height == 600) || (width == 400 && height == 300)
}

// DribbblePictureProblem says why a picture cannot become a shot, or nothing.
// Dribbble takes 400 x 300 and 800 x 600 only. A larger 4:3 picture is scaled
// down, but never cropped by more than a rounding error, and a GIF would lose
// its animation, so it has to fit already.
func DribbblePictureProblem(mimeType string, width, height int) string {
	if width <= 0 || height <= 0 || DribbbleExactSize(width, height) {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(mimeType), "image/gif") {
		return fmt.Sprintf("A GIF for Dribbble must be exactly 800 × 600 or 400 × 300 pixels. This one is %d × %d.", width, height)
	}
	if width < 400 || height < 300 {
		return fmt.Sprintf("Dribbble takes pictures of 800 × 600 or 400 × 300 pixels. This one is %d × %d, which is too small.", width, height)
	}
	if difference := width*3 - height*4; difference*100 > height*4 || -difference*100 > height*4 {
		return fmt.Sprintf("Dribbble takes pictures of 800 × 600 or 400 × 300 pixels. This one is %d × %d. Crop it to 4:3.", width, height)
	}
	if width*height > DribbbleMaxPixels {
		return fmt.Sprintf("This picture is %d × %d pixels, too large to scale down for Dribbble. Save it as 800 × 600.", width, height)
	}
	return ""
}

// ChatTextProblem says what is wrong with a chat message or a stream title, or
// nothing. kind is the message_type setting, where an empty one is a chat
// message; for Whop it is post_to, where an empty one is a forum post.
func ChatTextProblem(provider, kind, text string) string {
	switch strings.ToLower(provider) {
	case "twitch":
		if length := utf8.RuneCountInString(text); kind == "stream_info" && length > TwitchStreamTitleLimit {
			return fmt.Sprintf("A Twitch stream title has at most %d characters. This one has %d.", TwitchStreamTitleLimit, length)
		} else if length > TwitchTextLimit {
			return fmt.Sprintf("A Twitch chat message has at most %d characters. This one has %d.", TwitchTextLimit, length)
		}
	case "kick":
		if length := TextLength(provider, text); length > KickTextLimit {
			return fmt.Sprintf("A Kick chat message has at most %d characters. This one has %d.", KickTextLimit, length)
		}
		if len(text) > KickTextBytes {
			return fmt.Sprintf("Kick takes at most %d bytes of text, and this one has %d. Many letters and all emoji take several bytes. Shorten the text.", KickTextBytes, len(text))
		}
	case "whop":
		if length := utf8.RuneCountInString(text); kind == "chat" && length > WhopChatTextLimit {
			return fmt.Sprintf("A Whop chat message has at most %d characters. This one has %d.", WhopChatTextLimit, length)
		}
	}
	return ""
}
