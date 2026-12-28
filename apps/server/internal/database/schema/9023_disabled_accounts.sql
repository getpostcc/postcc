-- PostCC fork migration (see 9001 for the numbering rule).
--
-- An operator can disable an account. While disabled_at is set the person
-- cannot sign in, their API keys and connected apps do not work, and nothing
-- goes out from the organizations they own (services/disabledaccounts).
-- Clearing it turns the account on again; nothing is deleted.
--
-- The terms let us act at once for four reasons only, so an account is not
-- turned off without one of them, and the letter to the person names it. It is
-- cleared together with disabled_at.
--
-- disabled_told_at is the disabled_at the person was written to about, so each
-- time an account is turned off gives one letter.
ALTER TABLE users
    ADD COLUMN disabled_at timestamptz,
    ADD COLUMN disabled_reason text
        CHECK (disabled_reason IN ('abuse', 'security', 'legal', 'payment_fraud')),
    ADD COLUMN disabled_told_at timestamptz,
    ADD CONSTRAINT users_disabled_for_a_reason
        CHECK ((disabled_at IS NULL) = (disabled_reason IS NULL));

-- The admin console writes the column itself, so ending the sessions belongs
-- to the write: browser and phone sessions end at once and stay ended. The
-- console's own functions run with an empty search_path, so this one, and the
-- triggers it sets off, find the tables by the path of today.
CREATE FUNCTION end_sessions_of_disabled_account() RETURNS trigger
    LANGUAGE plpgsql SET search_path FROM CURRENT
    AS $$
BEGIN
    UPDATE user_sessions SET revoked_at = now() WHERE user_id = NEW.id AND revoked_at IS NULL;
    RETURN NEW;
END;
$$;

CREATE TRIGGER users_disabled_end_sessions
    AFTER UPDATE OF disabled_at ON users
    FOR EACH ROW
    WHEN (OLD.disabled_at IS NULL AND NEW.disabled_at IS NOT NULL)
    EXECUTE FUNCTION end_sessions_of_disabled_account();

-- A plan the server stops from renewing because its owners are disabled, and
-- renews again when one of them is back before it ended. asked_at is written
-- before the provider is asked to stop it: without it a plan that is about to
-- end was canceled by the customer, and stays canceled. last_error, attempts and retry_at show
-- the back office a provider that did not do it yet; the server keeps trying,
-- and tries within a minute once retry_at is cleared.
CREATE TABLE disabled_account_plans (
    organization_id text PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    provider_subscription_id text NOT NULL CHECK (btrim(provider_subscription_id) <> ''),
    created_at timestamptz NOT NULL,
    asked_at timestamptz,
    stopped_at timestamptz,
    attempts integer NOT NULL DEFAULT 0,
    last_error text NOT NULL DEFAULT '',
    retry_at timestamptz
);
