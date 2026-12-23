// Package userlanguage keeps the language a person uses the app in, so email
// can be written in it. The web app holds its language in the browser; the
// server learns it from the request that signs someone up and from the app
// when the language is chosen.
package userlanguage

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/uptrace/bun"
)

// cookieName is where the web app's language runtime (Paraglide) keeps the
// language a person chose.
const cookieName = "PARAGLIDE_LOCALE"

// languages are the languages the app is offered in
// (apps/web/project.inlang/settings.json).
var languages = []string{"en", "es", "fr", "de", "it", "pl", "sk", "ru", "pt", "pt-BR", "tr", "ja", "ko", "zh", "ar"}

// Normalize returns the app language a language tag stands for, or "" when the
// app is not offered in it. zh-CN reads as zh, and pt-BR stays pt-BR.
func Normalize(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	for _, language := range languages {
		if strings.EqualFold(language, tag) {
			return language
		}
	}
	primary, _, _ := strings.Cut(strings.ReplaceAll(tag, "_", "-"), "-")
	for _, language := range languages {
		if strings.EqualFold(language, primary) {
			return language
		}
	}
	return ""
}

// FromRequest reads the language of a browser request the way the web app
// decides it: the language the person chose, else the first language the
// browser prefers that the app is offered in. It returns "" when neither says.
func FromRequest(cookieHeader, acceptLanguage string) string {
	request := http.Request{Header: http.Header{"Cookie": []string{cookieHeader}}}
	if cookie, err := request.Cookie(cookieName); err == nil {
		if language := Normalize(cookie.Value); language != "" {
			return language
		}
	}
	for _, entry := range strings.Split(acceptLanguage, ",") {
		tag, quality, _ := strings.Cut(entry, ";")
		if strings.TrimSpace(quality) == "q=0" {
			continue
		}
		if language := Normalize(tag); language != "" {
			return language
		}
	}
	return ""
}

// Remember stores the language a person uses. An empty language is not a
// choice and leaves what is stored.
func Remember(ctx context.Context, db bun.IDB, userID, language string, now time.Time) error {
	language = Normalize(language)
	if userID == "" || language == "" {
		return nil
	}
	_, err := db.NewRaw(`
		INSERT INTO user_languages (user_id, language, updated_at) VALUES (?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET language = EXCLUDED.language, updated_at = EXCLUDED.updated_at
		WHERE user_languages.language <> EXCLUDED.language`, userID, language, now).Exec(ctx)
	return err
}

// Of returns the language a person uses, or "" when it is not known. Email is
// still sent when the language cannot be read, so a failure also reads as "".
func Of(ctx context.Context, db bun.IDB, userID string) string {
	var language string
	if err := db.NewRaw(`SELECT language FROM user_languages WHERE user_id = ?`, userID).Scan(ctx, &language); err != nil {
		return ""
	}
	return language
}

// OfEmail returns the language of the person who signs in with an address, or
// "" when nobody does or their language is not known.
func OfEmail(ctx context.Context, db bun.IDB, email string) string {
	var language string
	err := db.NewRaw(`
		SELECT l.language FROM user_languages l JOIN users u ON u.id = l.user_id
		WHERE u.email = ?`, strings.TrimSpace(email)).Scan(ctx, &language)
	if err != nil {
		return ""
	}
	return language
}
