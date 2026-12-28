package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/openpost/backend/internal/config"
	"github.com/openpost/backend/internal/models"
	"github.com/openpost/backend/internal/services/billing"
	"github.com/uptrace/bun"
)

// PostCC: gift-plan gives an account a plan nobody pays for, takes it back and
// lists who has one. It is how our own workspaces and the accounts with which
// the platforms review PostCC publish without a checkout.
type giftPlanCommand struct {
	email  string
	planID string
	remove bool
	list   bool
}

func parseGiftPlanCommand(args []string) (*giftPlanCommand, error) {
	command := &giftPlanCommand{}
	flags := flag.NewFlagSet("gift-plan", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&command.email, "email", "", "")
	flags.StringVar(&command.planID, "plan", billing.GiftedPlanID, "")
	flags.BoolVar(&command.remove, "remove", false, "")
	flags.BoolVar(&command.list, "list", false, "")
	if err := flags.Parse(args); err != nil {
		return nil, fmt.Errorf("gift-plan: %w", err)
	}
	command.email = strings.TrimSpace(command.email)
	switch {
	case flags.NArg() > 0:
		return nil, fmt.Errorf("gift-plan: unexpected argument %q", flags.Arg(0))
	case command.list && (command.email != "" || command.remove):
		return nil, errors.New("gift-plan --list takes nothing else")
	case !command.list && command.email == "":
		return nil, errors.New("gift-plan requires --email <address>, or --list")
	}
	if _, known := billing.GetPlanConfig(command.planID); !known {
		return nil, fmt.Errorf("gift-plan: unknown plan %q", command.planID)
	}
	return command, nil
}

type giftedOrganization struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type giftPlanResult struct {
	Status        string               `json:"status"`
	Email         string               `json:"email,omitempty"`
	PlanID        string               `json:"plan_id,omitempty"`
	Organizations []giftedOrganization `json:"organizations,omitempty"`
	Gifts         []billing.Gift       `json:"gifts,omitempty"`
}

func giftPlan(ctx context.Context, db *bun.DB, command *giftPlanCommand, now time.Time) (giftPlanResult, error) {
	if command.list {
		gifts, err := billing.Gifts(ctx, db)
		return giftPlanResult{Status: "listed", Gifts: gifts}, err
	}
	result := giftPlanResult{Status: "given", Email: command.email, PlanID: command.planID}
	var organizations []models.Organization
	var err error
	if command.remove {
		result.Status, result.PlanID = "removed", ""
		organizations, err = billing.TakeFromAccount(ctx, db, command.email)
	} else {
		organizations, err = billing.GiveToAccount(ctx, db, command.email, command.planID, now)
	}
	if err != nil {
		return giftPlanResult{}, err
	}
	for _, organization := range organizations {
		result.Organizations = append(result.Organizations, giftedOrganization{ID: organization.ID, Name: organization.Name})
	}
	return result, nil
}

// PostCC: refund-payment gives a payment back and ends the plan it was for, as
// the refund policy promises. Without --yes it only shows the payment.
type refundPaymentCommand struct {
	paymentID string
	reason    string
	confirmed bool
}

func parseRefundPaymentCommand(args []string) (*refundPaymentCommand, error) {
	command := &refundPaymentCommand{}
	flags := flag.NewFlagSet("refund-payment", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&command.paymentID, "payment", "", "")
	flags.StringVar(&command.reason, "reason", "", "")
	flags.BoolVar(&command.confirmed, "yes", false, "")
	if err := flags.Parse(args); err != nil {
		return nil, fmt.Errorf("refund-payment: %w", err)
	}
	if flags.NArg() > 0 {
		return nil, fmt.Errorf("refund-payment: unexpected argument %q", flags.Arg(0))
	}
	if command.paymentID = strings.TrimSpace(command.paymentID); command.paymentID == "" {
		return nil, errors.New("refund-payment requires --payment <txn_…>")
	}
	return command, nil
}

func newBillingService(db *bun.DB, cfg *config.Config) *billing.Service {
	return billing.NewService(db, cfg.PaddleWebhookSecret, billing.PaddleConfig{
		APIKey:               cfg.PaddleAPIKey,
		APIBaseURL:           cfg.PaddleAPIBaseURL,
		Environment:          cfg.PaddleEnvironment,
		ClientToken:          cfg.PaddleClientToken,
		AppURL:               cfg.FrontendURL,
		ReturnURL:            cfg.PaddleCheckoutReturnURL,
		DiscordWebhookURL:    cfg.BillingDiscordWebhookURL,
		PurchaseChoiceSecret: cfg.JWTSecret,
	})
}

// runPlanCommand runs gift-plan or refund-payment and prints its result. It
// reports whether the process was started for one of them.
func runPlanCommand(ctx context.Context, db *bun.DB, cfg *config.Config, command processCommand) (bool, error) {
	var result any
	var err error
	switch {
	case command.giftPlan != nil:
		result, err = giftPlan(ctx, db, command.giftPlan, time.Now().UTC())
	case command.refundPayment != nil:
		refund := command.refundPayment
		status := "preview"
		if refund.confirmed {
			status = "refunded"
		}
		var paid billing.RefundResult
		paid, err = newBillingService(db, cfg).RefundPayment(ctx, refund.paymentID, refund.reason, refund.confirmed)
		result = struct {
			Status string `json:"status"`
			billing.RefundResult
		}{status, paid}
	default:
		return false, nil
	}
	if err != nil {
		return true, err
	}
	return true, json.NewEncoder(os.Stdout).Encode(result)
}
