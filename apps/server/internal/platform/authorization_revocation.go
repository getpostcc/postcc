package platform

import "errors"

// ErrAuthorizationAlreadyInvalid reports that the provider no longer honours
// the credential it was asked to revoke: the owner removed the app at the
// provider, or the credential expired. An AuthorizationRevoker returns it so
// that removing a connection which is already dead at the provider is not
// mistaken for a provider outage.
var ErrAuthorizationAlreadyInvalid = errors.New("provider authorization is no longer valid")

// ErrRevocationRefused reports that the provider revokes nothing for this
// application, because it offers no request for it or until the application's
// owner changes something in their developer account.
// Trying again does not help the person who removes a connection, so it is
// removed here all the same and the operator reads the reason in the log.
var ErrRevocationRefused = errors.New("provider refuses revocation for this application")
