package models

import (
	"time"

	"github.com/uptrace/bun"
)

// UserSignUp is where an account came from, written once when it is made.
type UserSignUp struct {
	bun.BaseModel `bun:"table:user_sign_ups"`

	UserID string `bun:"user_id,pk"`
	// Surface is web, ios or android.
	Surface string `bun:"surface,notnull"`
	// Method is email, sso, or the provider the person signed in with.
	Method string `bun:"method,notnull"`
	// Source is nil when it was not recorded, and empty when the person came
	// directly.
	Source   *string `bun:"source"`
	Medium   string  `bun:"medium,notnull"`
	Campaign string  `bun:"campaign,notnull"`
	// Referrer is the host of the site the person came from.
	Referrer string `bun:"referrer,notnull"`
	// LandingPage is the path of the first page they opened.
	LandingPage string `bun:"landing_page,notnull"`
	// Country is a two-letter code, or empty.
	Country   string    `bun:"country,notnull"`
	CreatedAt time.Time `bun:"created_at,notnull"`
}
