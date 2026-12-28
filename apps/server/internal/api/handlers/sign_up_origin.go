package handlers

import (
	"context"
	"net/url"
	"strings"

	"github.com/openpost/backend/internal/api/middleware"
	"github.com/openpost/backend/internal/appclient"
	"github.com/openpost/backend/internal/services/signups"
)

// SignUpOrigin is what the sign-up page knows about how the person got there.
// Nothing in it can refuse a sign-up: what does not fit is dropped.
type SignUpOrigin struct {
	Source      string `json:"source,omitempty" query:"from_source" doc:"Campaign source, such as utm_source"`
	Medium      string `json:"medium,omitempty" query:"from_medium" doc:"Campaign medium, such as utm_medium"`
	Campaign    string `json:"campaign,omitempty" query:"from_campaign" doc:"Campaign name, such as utm_campaign"`
	Referrer    string `json:"referrer,omitempty" query:"from_site" doc:"Host of the site the person came from"`
	LandingPage string `json:"landing_page,omitempty" query:"from_page" doc:"Path of the first page the person opened"`
}

// addTo hands the origin back to the sign-up page, under the names it reads.
func (o SignUpOrigin) addTo(query url.Values) {
	for name, value := range map[string]string{
		"from_source": o.Source, "from_medium": o.Medium, "from_campaign": o.Campaign,
		"from_site": o.Referrer, "from_page": o.LandingPage,
	} {
		if value != "" {
			query.Set(name, value)
		}
	}
}

// signUpOrigin joins what the page reports with what the request shows. A page
// that reports nothing leaves the source unknown. inApp says that a phone app
// opened this page in the phone's browser.
func signUpOrigin(ctx context.Context, reported *SignUpOrigin, inApp bool) signups.Origin {
	if reported == nil {
		reported = &SignUpOrigin{}
	}
	surface := appclient.Web
	if app := middleware.GetRequestApp(ctx); app != nil {
		surface = app.Platform
	} else if inApp {
		surface = phoneOf(middleware.GetUserAgent(ctx))
	}
	return signups.Origin{
		Surface: surface, Country: middleware.ClientCountry(ctx),
		Source: reported.Source, Medium: reported.Medium, Campaign: reported.Campaign,
		Referrer: reported.Referrer, LandingPage: reported.LandingPage,
		Reported: *reported != SignUpOrigin{},
	}
}

// phoneOf reads the phone from its browser's name. Safari on an iPad calls
// itself a Mac.
func phoneOf(userAgent string) string {
	if strings.Contains(strings.ToLower(userAgent), "android") {
		return appclient.Android
	}
	return appclient.IOS
}
