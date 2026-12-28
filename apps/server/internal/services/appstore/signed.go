// Package appstore asks the App Store about the subscriptions that PostCC's
// iPhone app sells, and reads what the App Store tells the server (PostCC).
//
// Nothing here believes a phone: what it hands over is signed by Apple, the
// signature is checked against Apple's root certificate, and the state of the
// subscription is then asked for at Apple.
//
// Apple's documentation, read 2026-12-28:
// https://developer.apple.com/documentation/appstoreserverapi and
// https://developer.apple.com/documentation/appstoreservernotifications. The
// checks are those of Apple's own server library
// (https://github.com/apple/app-store-server-library-java).
package appstore

import (
	"crypto/x509"
	_ "embed"
	"encoding/asn1"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"time"

	"github.com/go-jose/go-jose/v4"
)

//go:embed apple_root_ca_g3.pem
var appleRootPEM []byte

// ErrNotFromApple marks data that Apple did not sign for this app.
var ErrNotFromApple = errors.New("the App Store did not sign this for the app")

// What Apple's certificates for signed data carry: the first is on the one that
// signs, the second on the one that issued it.
var (
	signsForAppStore = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 11, 1}
	issuesForApple   = asn1.ObjectIdentifier{1, 2, 840, 113635, 100, 6, 2, 1}
)

func appleRoot() (*x509.Certificate, error) {
	block, _ := pem.Decode(appleRootPEM)
	if block == nil {
		return nil, errors.New("reading Apple's root certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

// milliseconds is a time as Apple writes it.
type milliseconds int64

func (m milliseconds) time() time.Time {
	if m == 0 {
		return time.Time{}
	}
	return time.UnixMilli(int64(m)).UTC()
}

// open checks the signature of a JWS and reads its payload. The certificates
// are judged by the day the data was signed, as Apple's library does: a phone
// may hand over a purchase again long after.
func open[T any](root *x509.Certificate, signed string, payload *T) error {
	jws, err := jose.ParseSignedCompact(signed, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil || len(jws.Signatures) != 1 {
		return fmt.Errorf("%w: it is no signed data", ErrNotFromApple)
	}
	var dated struct {
		SignedDate milliseconds `json:"signedDate"`
	}
	if err := json.Unmarshal(jws.UnsafePayloadWithoutVerification(), &dated); err != nil || dated.SignedDate == 0 {
		return fmt.Errorf("%w: it does not say when it was signed", ErrNotFromApple)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	chains, err := jws.Signatures[0].Protected.Certificates(x509.VerifyOptions{
		Roots: roots, CurrentTime: dated.SignedDate.time(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
	})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotFromApple, err)
	}
	for _, chain := range chains {
		if len(chain) != 3 || !carries(chain[0], signsForAppStore) || !carries(chain[1], issuesForApple) {
			continue
		}
		verified, err := jws.Verify(chain[0].PublicKey)
		if err != nil {
			return fmt.Errorf("%w: the signature is wrong", ErrNotFromApple)
		}
		if err := json.Unmarshal(verified, payload); err != nil {
			return fmt.Errorf("reading signed data of the App Store: %w", err)
		}
		return nil
	}
	return fmt.Errorf("%w: the certificate is not one for the App Store", ErrNotFromApple)
}

func carries(certificate *x509.Certificate, oid asn1.ObjectIdentifier) bool {
	for _, extension := range certificate.Extensions {
		if extension.Id.Equal(oid) {
			return true
		}
	}
	return false
}
