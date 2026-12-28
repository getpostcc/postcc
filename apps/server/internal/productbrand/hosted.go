package productbrand

// Facts about the hosted PostCC service. The public website (apps/site) is the
// source for the pages these point at; keep both in step.
const (
	// SiteURL is the public website.
	SiteURL = "https://getpostcc.com"
	// AppURL is where the hosted app is served.
	AppURL = "https://app.getpostcc.com"
	// PricingURL lists the plans.
	PricingURL = SiteURL + "/pricing"
	// TermsURL and PrivacyURL are the documents a hosted account accepts.
	TermsURL   = SiteURL + "/terms"
	PrivacyURL = SiteURL + "/privacy"
	// TermsVersion and PrivacyVersion name the accepted text. Changing either
	// asks every hosted user to accept again at their next sign-in, so change
	// one only when that document's meaning changed, and to the date the new
	// text took effect.
	TermsVersion   = "2026-12-28"
	PrivacyVersion = "2026-12-28"
	// HelpURL is the help center; its AI assistant guide explains MCP.
	HelpURL            = SiteURL + "/help/"
	AIAssistantHelpURL = HelpURL + "ai-assistant/"
	// IconURL is the app icon, served by the website.
	IconURL = SiteURL + "/app-icon.svg"
	// AppOpenURL opens the phone app and carries nothing: any other app can
	// register the same scheme. Results travel by applinks alone.
	AppOpenURL = "postcc://open"
	// AppAndroidPackage names the phone app on Android.
	AppAndroidPackage = "com.getpostcc.app"
	// SupportEmail receives questions from hosted users.
	SupportEmail = "support@getpostcc.com"
)

// How a Workspace webhook request names its sender. Receivers read these
// headers, so they are part of the public contract: do not rename them.
const (
	WebhookHeaderPrefix = "X-PostCC-"
	WebhookUserAgent    = "PostCC-Webhooks/1.0"
)
