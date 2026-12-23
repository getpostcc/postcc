package platform

// AccountContentOrigin identifies where analytics content was published.
// OpenPost only tracks content published through OpenPost; there is no
// inventory for content published elsewhere.
type AccountContentOrigin string

// AccountContentOriginOpenPost is the value the API answers with.
// accountContentOriginEarlier is what it was before the rename; requests that
// still send it are accepted. The identifier keeps its upstream name.
const (
	AccountContentOriginOpenPost AccountContentOrigin = "postcc"
	accountContentOriginEarlier  AccountContentOrigin = "openpost"
)

// IsManagedContentOrigin reports whether a reference type names content
// published through this service, under the current value or the earlier one.
func IsManagedContentOrigin(value string) bool {
	switch AccountContentOrigin(value) {
	case AccountContentOriginOpenPost, accountContentOriginEarlier:
		return true
	}
	return false
}

const (
	AccountContentMaxTextCharacters  = 10_000
	AccountContentMaxTitleCharacters = 500
)
