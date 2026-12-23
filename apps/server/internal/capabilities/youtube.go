package capabilities

const (
	youtubeTermsURL               = "https://www.youtube.com/t/terms"
	youtubeCommunityGuidelinesURL = "https://www.youtube.com/t/community_guidelines"
)

// youtubeNotices carries the warning the YouTube API Services Terms of Service
// require on the screen where a user starts an upload (section 9.1, "Required
// Notice"), in the client's language and with the terms URL:
// https://developers.google.com/youtube/terms/api-services-terms-of-service#notices-to-users
// The wording follows that section, with "By clicking 'upload'" as "By
// posting" because the button here publishes, schedules or queues the video.
func youtubeNotices() []SettingNotice {
	return []SettingNotice{{
		Key: "youtube_upload_terms", Placement: NoticePlacementPublish,
		Text: "By posting, you certify that the content you are uploading complies with the YouTube Terms of Service (including the YouTube Community Guidelines). Please be sure not to violate others' copyright or privacy rights.",
		Links: []NoticeLink{
			{Label: "YouTube Terms of Service", URL: youtubeTermsURL},
			{Label: "YouTube Community Guidelines", URL: youtubeCommunityGuidelinesURL},
		},
	}}
}
