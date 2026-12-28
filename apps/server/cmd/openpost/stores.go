package main

import (
	"fmt"

	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/appstore"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/openpost/backend/internal/services/playstore"
)

// sellInPhoneStores lets the App Store and Google Play sell the plans, each one
// once its settings are there (PostCC, docs/postcc/payments.md).
func sellInPhoneStores(plans *billing.Service, cfg *config.Config) error {
	apple := appstore.Config{
		PrivateKey: cfg.AppStorePrivateKey, KeyID: cfg.AppStoreKeyID,
		IssuerID: cfg.AppStoreIssuerID, BundleID: cfg.AppStoreBundleID,
	}
	if apple.Configured() {
		store, err := appstore.New(apple)
		if err != nil {
			return fmt.Errorf("OPENPOST_APP_STORE_*: %w", err)
		}
		plans.UseStore(models.BillingProviderAppStore, store)
	}
	google := playstore.Config{
		ServiceAccount: cfg.GooglePlayServiceAccount, Package: cfg.GooglePlayPackage,
		NewsAudience: cfg.GooglePlayNewsAudience, NewsEmail: cfg.GooglePlayNewsEmail,
	}
	if google.Configured() {
		store, err := playstore.New(google)
		if err != nil {
			return fmt.Errorf("OPENPOST_GOOGLE_PLAY_*: %w", err)
		}
		plans.UseStore(models.BillingProviderGooglePlay, store)
	}
	return nil
}
