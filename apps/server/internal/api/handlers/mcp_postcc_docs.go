package handlers

import "github.com/openpost/backend/internal/productbrand"

// PostCC's help lives on its website (apps/site), not in the upstream /docs
// pages, which describe OpenPost features PostCC does not offer. In publish
// mode search_docs searches this list instead, and each result is a full
// address. TestMCPPostCCDocsMatchTheWebsite keeps every entry on a page the
// website builds.
var mcpPostCCDocRegistry = []mcpDocEntry{
	{Title: "Getting started", Path: productbrand.HelpURL + "getting-started/", Snippet: "From sign-up to the first post in five steps: account, workspace, connected accounts, the post, publish or schedule.", Keywords: "start begin first post sign up workspace onboard quickstart"},
	{Title: "Connecting platform accounts", Path: productbrand.HelpURL + "connect-accounts/", Snippet: "How to connect each platform, what it needs first (such as a professional Instagram account or a Facebook Page), and what to do when an account stops working.", Keywords: "connect account accounts reconnect expired youtube tiktok instagram facebook threads linkedin bluesky mastodon telegram discord professional business page channel"},
	{Title: "Connecting your AI assistant", Path: productbrand.AIAssistantHelpURL, Snippet: "The address to add, the steps for Claude, ChatGPT, Codex and Cursor, what to ask, and how to remove an assistant's access.", Keywords: "mcp assistant ai claude chatgpt codex cursor connect address oauth revoke remove access token"},
	{Title: "When a post fails", Path: productbrand.HelpURL + "failed-posts/", Snippet: "Where to see why a post failed, the common reasons, and how to send it again.", Keywords: "failed failure error retry send again reason troubleshooting"},
	{Title: "Publishing", Path: productbrand.SiteURL + "/features/publish/", Snippet: "Upload once, fill in what each platform asks for, see each preview, and post.", Keywords: "publish post video upload preview schedule caption title settings privacy requirements"},
	{Title: "Languages", Path: productbrand.SiteURL + "/features/languages/", Snippet: "Titles and descriptions in several languages; YouTube shows viewers the one in their language.", Keywords: "language languages translate translation multilingual localized title description youtube"},
	{Title: "Calendar and posting plans", Path: productbrand.SiteURL + "/features/calendar/", Snippet: "See every post by day, keep posting times in a plan, and fill the open times.", Keywords: "calendar posting plan schedule times slots queue week"},
	{Title: "Results", Path: productbrand.SiteURL + "/features/results/", Snippet: "Views, engagement, new followers and posts out, against the period before.", Keywords: "results analytics metrics views likes followers engagement performance"},
	{Title: "Comments", Path: productbrand.SiteURL + "/features/comments/", Snippet: "Read and answer comments from every account in one place.", Keywords: "comments reply replies inbox engagement"},
	{Title: "Pricing", Path: productbrand.PricingURL, Snippet: "The three plans, how many accounts and people each includes, and the free trial.", Keywords: "pricing price plan plans cost free trial limit allowance upgrade billing"},
	{Title: "Privacy policy", Path: productbrand.PrivacyURL, Snippet: "What PostCC reads from connected platforms and how it is used and kept.", Keywords: "privacy data policy platform data"},
	{Title: "Deleting your data", Path: productbrand.SiteURL + "/data-deletion", Snippet: "Remove a connected account and its data, or delete the whole PostCC account.", Keywords: "delete deletion data remove account disconnect"},
}

// mcpPostCCDocsHint points an assistant at the tool that answers what a
// platform asks for, which no help page lists field by field.
const mcpPostCCDocsHint = " For what a platform asks for in a post (fields, limits, settings), call describe_destinations with the account instead."
