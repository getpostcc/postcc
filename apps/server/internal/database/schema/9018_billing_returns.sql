-- PostCC fork migration (see 9001 for the numbering rule).
--
-- A subscription that was paid for and did not become a plan: the organization
-- already had one, the free trial was used before, the same checkout was paid
-- twice, or the checkout had been given up. It is ended at the payment provider
-- and everything it charged goes back. The row is done only when both have
-- happened; until then the server tries again, and it tells the operators when
-- that keeps failing. No foreign key: it outlives the organization.
CREATE TABLE billing_returns (
    provider_subscription_id text PRIMARY KEY CHECK (btrim(provider_subscription_id) <> ''),
    provider text NOT NULL,
    organization_id text NOT NULL,
    checkout_attempt_id text NOT NULL DEFAULT '',
    reason text NOT NULL CHECK (reason IN ('second_plan', 'trial_used', 'second_payment', 'checkout_canceled')),
    -- Whether money was taken: a trial takes none.
    charged boolean NOT NULL,
    created_at timestamptz NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL,
    last_error text NOT NULL DEFAULT '',
    operators_told_at timestamptz,
    settled_at timestamptz
);

CREATE INDEX billing_returns_open_idx ON billing_returns (next_attempt_at) WHERE settled_at IS NULL;
CREATE INDEX billing_returns_checkout_idx ON billing_returns (checkout_attempt_id);
