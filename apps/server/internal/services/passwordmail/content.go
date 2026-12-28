package passwordmail

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/openpost/backend/internal/productbrand"
	"github.com/openpost/backend/internal/servertext"
	"github.com/openpost/backend/internal/services/transactionalmail"
)

var verificationCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

type messageContent struct {
	Subject string
	Text    string
	HTML    string
}

func resetContent(message ResetMessage) (messageContent, error) {
	resetURL := strings.TrimSpace(message.ResetURL)
	if resetURL == "" {
		return messageContent{}, fmt.Errorf("password reset URL is required")
	}
	w := wordsFor(message.Language)
	expires := fmt.Sprintf(w.linkExpires, w.validFor(time.Until(message.ExpiresAt)))
	text := w.resetIntro + "\n\n" +
		w.resetOpen + "\n" + resetURL + "\n\n" +
		expires + "\n" +
		w.resetIgnore + "\n"
	htmlBody := `<p>` + html.EscapeString(w.resetIntro) + `</p>` +
		`<p><a href="` + html.EscapeString(resetURL) + `">` + html.EscapeString(w.resetChoose) + `</a></p>` +
		`<p>` + html.EscapeString(expires) + `</p>` +
		`<p>` + html.EscapeString(w.resetIgnore) + `</p>`
	return messageContent{Subject: w.resetSubject, Text: text, HTML: htmlBody}, nil
}

func verificationContent(message VerificationMessage) (messageContent, error) {
	code := strings.TrimSpace(message.Code)
	if !verificationCodePattern.MatchString(code) {
		return messageContent{}, fmt.Errorf("email verification code must contain six digits")
	}
	w := wordsFor(message.Language)
	expires := fmt.Sprintf(w.codeExpires, w.validFor(time.Until(message.ExpiresAt)))
	text := w.verifyIntro + "\n\n" + code + "\n\n" +
		expires + "\n" +
		w.verifyIgnore + "\n"
	htmlBody := `<p>` + html.EscapeString(w.verifyIntro) + `</p>` +
		`<p style="font-size:32px;font-weight:700;letter-spacing:0.2em">` + code + `</p>` +
		`<p>` + html.EscapeString(expires) + `</p>` +
		`<p>` + html.EscapeString(w.verifyIgnore) + `</p>`
	return messageContent{Subject: w.verifySubject, Text: text, HTML: htmlBody}, nil
}

func notificationContent(message notificationMessage) (messageContent, error) {
	// The server writes a notification's title and body in English; the
	// catalogue of the recipient's language has the ones it knows.
	title := productText(message.Language, strings.Join(strings.Fields(strings.TrimSpace(message.Title)), " "))
	if title == "" {
		return messageContent{}, fmt.Errorf("notification title is required")
	}
	if len([]rune(title)) > 160 {
		return messageContent{}, fmt.Errorf("notification title must not exceed 160 characters")
	}
	body := productText(message.Language, strings.TrimSpace(message.Body))
	if len([]rune(body)) > 2_000 {
		return messageContent{}, fmt.Errorf("notification body must not exceed 2000 characters")
	}
	actionURL, err := absoluteHTTPURL(message.ActionURL)
	if err != nil {
		return messageContent{}, fmt.Errorf("invalid notification action URL: %w", err)
	}
	preferencesURL, err := absoluteHTTPURL(message.PreferencesURL)
	if err != nil {
		return messageContent{}, fmt.Errorf("invalid notification preferences URL: %w", err)
	}
	w := wordsFor(message.Language)

	textParts := []string{title}
	if body != "" {
		textParts = append(textParts, body)
	}
	if actionURL != "" {
		textParts = append(textParts, w.review+w.colon+"\n"+actionURL)
	}
	if preferencesURL != "" {
		textParts = append(textParts, w.preferences+w.colon+"\n"+preferencesURL)
	}

	htmlParts := []string{`<h1 style="font-size:20px;line-height:1.35">` + html.EscapeString(title) + `</h1>`}
	if body != "" {
		for paragraph := range strings.SplitSeq(body, "\n\n") {
			htmlParts = append(htmlParts, `<p>`+html.EscapeString(paragraph)+`</p>`)
		}
	}
	if actionURL != "" {
		htmlParts = append(htmlParts, `<p><a href="`+html.EscapeString(actionURL)+`">`+html.EscapeString(w.review)+`</a></p>`)
	}
	if preferencesURL != "" {
		htmlParts = append(htmlParts, `<p style="font-size:12px"><a href="`+
			html.EscapeString(preferencesURL)+`">`+html.EscapeString(w.preferences)+`</a></p>`)
	}

	return messageContent{
		Subject: w.subjectPrefix + title,
		Text:    strings.Join(textParts, "\n\n") + "\n",
		HTML:    strings.Join(htmlParts, ""),
	}, nil
}

func workspaceInvitationContent(message transactionalmail.WorkspaceInvitationMessage) (messageContent, error) {
	workspaceName := strings.Join(strings.Fields(strings.TrimSpace(message.WorkspaceName)), " ")
	if workspaceName == "" {
		return messageContent{}, fmt.Errorf("workspace name is required")
	}
	inviterName := strings.Join(strings.Fields(strings.TrimSpace(message.InviterName)), " ")
	if inviterName == "" {
		return messageContent{}, fmt.Errorf("workspace invitation inviter is required")
	}
	w := wordsFor(message.Language)
	roleLabel := w.roles[strings.ToLower(strings.TrimSpace(message.Role))]
	if roleLabel == "" {
		return messageContent{}, fmt.Errorf("workspace invitation role is invalid")
	}
	acceptURL, err := absoluteHTTPURL(message.AcceptURL)
	if err != nil || acceptURL == "" {
		return messageContent{}, fmt.Errorf("invalid workspace invitation acceptance URL")
	}
	if message.ExpiresAt.IsZero() {
		return messageContent{}, fmt.Errorf("workspace invitation expiry is required")
	}
	expires := fmt.Sprintf(w.linkExpires, w.validFor(time.Until(message.ExpiresAt)))
	role := fmt.Sprintf(w.inviteRole, roleLabel)
	text := fmt.Sprintf(w.inviteIntro, inviterName, workspaceName) + "\n\n" +
		role + "\n" +
		w.inviteAccept + "\n" + acceptURL + "\n\n" +
		expires + "\n" +
		w.inviteIgnore + "\n"
	htmlBody := `<p>` + fmt.Sprintf(w.inviteHTML, html.EscapeString(inviterName), html.EscapeString(workspaceName)) + `</p>` +
		`<p>` + html.EscapeString(role) + `</p>` +
		`<p><a href="` + html.EscapeString(acceptURL) + `">` + html.EscapeString(w.inviteButton) + `</a></p>` +
		`<p>` + html.EscapeString(expires) + `</p>` +
		`<p>` + html.EscapeString(w.inviteIgnore) + `</p>`
	return messageContent{Subject: fmt.Sprintf(w.inviteSubject, workspaceName), Text: text, HTML: htmlBody}, nil
}

// productText puts server-written text in the recipient's language and names
// the product as this distribution does. Text that predates the name, or that
// upstream wrote, still says OpenPost; the catalogue is matched against it as
// written, so the name changes last.
func productText(language, text string) string {
	return strings.ReplaceAll(servertext.Translate(language, text), productbrand.UpstreamName, productbrand.Name)
}

func absoluteHTTPURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return "", fmt.Errorf("URL must be absolute HTTP or HTTPS")
	}
	return parsed.String(), nil
}
