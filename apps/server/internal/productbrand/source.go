package productbrand

import "strings"

// SourceLink is the address of the source code of the running version, which
// AGPL-3.0 section 13 has a network service offer its users. The configured
// address may contain {commit}, so that it follows each release. It is empty
// when nothing is configured, or when the address needs a commit this build
// does not know.
func SourceLink(configured, commit string) string {
	link := strings.TrimSpace(configured)
	if !strings.HasPrefix(link, "https://") && !strings.HasPrefix(link, "http://") {
		return ""
	}
	if !strings.Contains(link, "{commit}") {
		return link
	}
	commit = strings.TrimSuffix(commit, "-dirty")
	if commit == "" || commit == "unknown" {
		return ""
	}
	return strings.ReplaceAll(link, "{commit}", commit[:min(len(commit), 12)])
}
