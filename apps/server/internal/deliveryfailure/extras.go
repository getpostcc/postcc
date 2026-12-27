package deliveryfailure

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/openpost/backend/internal/platform"
)

// Why a platform did not take a cover, caption file or playlist entry of a
// post that is out. The app words them; see missing-extras.ts.
const (
	// ExtraBusy passes by itself, so PostCC tries again.
	ExtraBusy        = "busy"
	ExtraVerifyPhone = "verify_phone"
	ExtraReconnect   = "reconnect"
	ExtraPermission  = "permission"
	ExtraDailyQuota  = "daily_quota"
	ExtraNotFound    = "not_found"
	ExtraRefused     = "refused"
)

// MissingExtraReason names why an extra is missing and whether trying again
// without a person can help. Only an answer of the platform counts as a
// refusal: a file or a row that could not be read may be readable a moment
// later, and is not the platform's doing.
func MissingExtraReason(err error) (reason string, passes bool) {
	failure := Classify(err)
	var answer *platform.HTTPError
	if !errors.As(err, &answer) {
		var credential CredentialCauseError
		if errors.As(err, &credential) && failure.Action == ActionReconnect && !isDatabaseFailure(err) {
			return ExtraReconnect, false
		}
		return ExtraBusy, true
	}
	switch {
	case failure.Code == platform.YouTubeThumbnailVerificationCode:
		return ExtraVerifyPhone, false
	case failure.Code == platform.YouTubeDailyQuotaCode:
		return ExtraDailyQuota, false
	case failure.Retryable:
		return ExtraBusy, true
	case failure.Action == ActionReconnect:
		return ExtraReconnect, false
	case answer.StatusCode == http.StatusNotFound:
		return ExtraNotFound, false
	case failure.Kind == KindPermission:
		return ExtraPermission, false
	default:
		return ExtraRefused, false
	}
}

// isDatabaseFailure tells a sign-in PostCC could not read from one that ended.
func isDatabaseFailure(err error) bool {
	var answer *pgconn.PgError
	return errors.As(err, &answer) || errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone)
}
