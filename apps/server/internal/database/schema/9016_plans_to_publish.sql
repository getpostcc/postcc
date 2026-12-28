-- PostCC fork migration (see 9001 for the numbering rule).
--
-- The free plan is gone. Signing up, connecting accounts and writing cost
-- nothing; whatever goes out needs a running plan, and a first plan starts with
-- a trial that asks for a payment method.

-- A checkout is one Paddle transaction, opened by the server. trial_days is
-- what it was opened with: zero when the trial had been used before.
ALTER TABLE billing_checkout_attempts
    ADD COLUMN provider_transaction_id text NOT NULL DEFAULT '',
    ADD COLUMN trial_days integer NOT NULL DEFAULT 0;

-- When a subscription stopped for good, so people are told since when their
-- posts wait; and how often it is billed, which only the provider's price knew.
-- An empty period is a plan nobody is billed for.
ALTER TABLE billing_subscriptions
    ADD COLUMN ended_at timestamptz,
    ADD COLUMN billing_period text NOT NULL DEFAULT ''
        CHECK (billing_period IN ('', 'monthly', 'annual'));

-- Money that came in for a plan, and money that went back, one row each. id is
-- the provider's own (Paddle txn_ and adj_), so a repeated notice counts once.
-- Amounts are in the currency's smallest unit. amount_minor is what was
-- collected without tax, after credit; a refund is negative. The zero with
-- which a trial starts is not written. No foreign key: the books outlive the
-- organization.
CREATE TABLE billing_payments (
    id text PRIMARY KEY CHECK (btrim(id) <> ''),
    provider text NOT NULL DEFAULT 'paddle',
    kind text NOT NULL CHECK (kind IN ('payment', 'refund')),
    organization_id text NOT NULL,
    provider_subscription_id text NOT NULL DEFAULT '',
    provider_payment_id text NOT NULL DEFAULT '',
    plan_id text NOT NULL DEFAULT '',
    billing_period text NOT NULL DEFAULT '' CHECK (billing_period IN ('', 'monthly', 'annual')),
    currency text NOT NULL,
    amount_minor bigint NOT NULL,
    tax_minor bigint NOT NULL DEFAULT 0,
    fee_minor bigint NOT NULL DEFAULT 0,
    paid_at timestamptz NOT NULL
);

CREATE INDEX billing_payments_paid_at_idx ON billing_payments (paid_at);
CREATE INDEX billing_payments_organization_idx ON billing_payments (organization_id);

-- A longer trial that the back office asked for. It only writes the row; the
-- server moves the date at the payment provider and notes here when it did, or
-- why it could not.
CREATE TABLE trial_extensions (
    id text PRIMARY KEY CHECK (btrim(id) <> ''),
    organization_id text NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    provider_subscription_id text NOT NULL,
    trial_ends_at timestamptz NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT now(),
    applied_at timestamptz,
    refusal text NOT NULL DEFAULT ''
);

CREATE INDEX trial_extensions_due_idx ON trial_extensions (requested_at)
    WHERE applied_at IS NULL AND refusal = '';

-- One trial for an organization and for a person. mailbox_key is a keyed
-- one-way hash of email_identity (9010); the address itself is not kept, so a
-- row can outlive the account it came from. Rows of organizations that are
-- gone are removed after twelve months.
CREATE TABLE plan_trials (
    organization_id text NOT NULL,
    mailbox_key text NOT NULL CHECK (btrim(mailbox_key) <> ''),
    started_at timestamptz NOT NULL,
    PRIMARY KEY (organization_id, mailbox_key)
);

CREATE INDEX plan_trials_mailbox_idx ON plan_trials (mailbox_key);

-- A notice about a plan that was sent for a period, so the hourly sweep that
-- finds the same state again does not send it twice.
CREATE TABLE plan_notices (
    organization_id text NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (btrim(kind) <> ''),
    period text NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (organization_id, kind, period)
);

-- A post whose time came while no plan was running. It stays scheduled and
-- nothing of it was sent; it goes out once somebody gives it a new time.
ALTER TABLE publications
    ADD COLUMN held_at timestamptz;

CREATE INDEX publications_held_idx ON publications (workspace_id) WHERE held_at IS NOT NULL;

-- The organizations that were here before sending needed a plan and have none.
-- The hosted service gives them one when it first starts with this version,
-- before it asks anybody for a plan, and empties the table. A self-hosted
-- instance has no plans and leaves it alone.
CREATE TABLE plan_gifts_due (
    organization_id text PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE
);

INSERT INTO plan_gifts_due (organization_id)
SELECT organization.id
FROM organizations organization
WHERE NOT EXISTS (
    SELECT 1 FROM billing_subscriptions subscription
    WHERE subscription.organization_id = organization.id
        AND lower(subscription.status) IN ('active', 'trialing')
);

-- What people earned and used on the free plan, kept for when they come back
-- (9008, 9010). Nobody is owed it any more, and the privacy policy keeps no
-- more about a deleted account than plan_trials holds. The tables stay, so the
-- version before this one still runs on this database.
DELETE FROM carried_allowance_grants;
DELETE FROM carried_usage;
DELETE FROM departed_allowance_grants;
DELETE FROM departed_usage;
