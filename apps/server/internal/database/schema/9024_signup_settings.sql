-- Who can sign up, as the operator sets it while the service runs. At most one
-- row. Without it the deployment's own settings hold.
CREATE TABLE signup_settings (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    -- true: newcomers can only join the waitlist.
    waitlist_only boolean NOT NULL,
    -- Sign-up closes once there are this many accounts. 0 sets no limit.
    account_limit integer NOT NULL CHECK (account_limit >= 0),
    updated_at timestamptz NOT NULL DEFAULT now()
);
