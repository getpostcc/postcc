-- PostCC fork migration (see 9001 for the numbering rule).
--
-- Workspace webhooks: a Workspace admin gives an https address and picks
-- events, and PostCC sends a signed request there when a post is published,
-- fails, is scheduled or is cancelled. They reuse the external application
-- webhook tables and delivery job. A subscription without an installation is
-- owned by its Workspace; one with an installation stays what it was.
ALTER TABLE external_webhook_subscriptions
    ALTER COLUMN installation_id DROP NOT NULL,
    ADD COLUMN created_by_id character varying REFERENCES users (id) ON DELETE SET NULL;

-- An installation's subscription goes with its Workspace grant. A Workspace's
-- own subscription has no grant, so it is tied to the Workspace directly.
ALTER TABLE external_webhook_subscriptions
    ADD CONSTRAINT external_webhook_subscriptions_workspace_id_fkey FOREIGN KEY (workspace_id) REFERENCES workspaces (id) ON DELETE CASCADE;

CREATE INDEX external_webhook_subscriptions_workspace_owned_idx ON external_webhook_subscriptions (workspace_id)
WHERE
    installation_id IS NULL AND revoked_at IS NULL;
