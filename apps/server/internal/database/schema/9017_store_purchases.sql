-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Plans bought inside the phone apps. The App Store or Google Play takes the
-- money; billing_subscriptions holds the plan like any other.

-- A purchase is opened here before the store is asked for the money, and the
-- app hands its id to the store, so every payment names its organization.
-- subscription_id is what the store calls the subscription, once it is bought,
-- and store_customer who paid: Apple has one ID for an Apple Account, whoever
-- is signed in to the app.
CREATE TABLE store_purchases (
    id text PRIMARY KEY CHECK (btrim(id) <> ''),
    organization_id text NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id text NOT NULL,
    store text NOT NULL CHECK (store IN ('app_store', 'google_play')),
    product_id text NOT NULL,
    subscription_id text NOT NULL DEFAULT '',
    store_customer text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX store_purchases_subscription_idx ON store_purchases (store, subscription_id)
    WHERE subscription_id <> '';
CREATE INDEX store_purchases_organization_idx ON store_purchases (organization_id);

-- A test purchase, as the people who review the apps make one: the plan runs,
-- but nobody paid, so it is never counted as income.
ALTER TABLE billing_subscriptions
    ADD COLUMN sandbox boolean NOT NULL DEFAULT false;
