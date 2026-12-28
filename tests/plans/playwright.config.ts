import { defineConfig } from "@playwright/test";
import { fileURLToPath } from "node:url";

import { adminDatabaseURL, e2eDatabaseName, e2eDatabaseURL } from "../app/database";
import appConfig from "../app/playwright.config";

// The hosted service as customers meet it: sign-up with a code by mail, the rule
// that sending needs a plan, and a stand-in for Paddle that takes payments.
// Cloud mode itself refuses private addresses, and with them every stand-in, so
// the server is self-hosted with the hosted rules switched on; the pages are
// marked as hosted by the tests (markHostedEdition).
const repositoryRoot = fileURLToPath(new URL("../..", import.meta.url));
const host = "127.0.0.1";
const port = Number(process.env.OPENPOST_APP_E2E_PORT ?? 18180);
export const ports = {
  app: port,
  boundary: port + 12,
  smtp: port + 13,
  mastodon: port + 14,
  paddle: port + 15,
};
const baseURL = `http://${host}:${port}`;
const secret = "e2e-paddle-webhook-secret";
const certificate = `/tmp/openpost-plans-e2e-${port}-mastodon.crt`;
const key = `/tmp/openpost-plans-e2e-${port}-mastodon.key`;
const serverBinary = process.env.OPENPOST_APP_E2E_SERVER_BINARY;
const reuseExistingServer = process.env.OPENPOST_APP_E2E_REUSE_SERVER === "1";
const databaseName = e2eDatabaseName(port);

export default defineConfig({
  ...appConfig,
  testDir: ".",
  testMatch: "*.spec.ts",
  testIgnore: undefined,
  outputDir: `${repositoryRoot}/test-results/plans`,
  // Every page here waits for the server and the payment stand-in as well.
  expect: { ...appConfig.expect, timeout: 15_000 },
  workers: Number(process.env.OPENPOST_APP_E2E_WORKERS ?? 2),
  webServer: [
    {
      cwd: repositoryRoot,
      command: [
        `rm -f ${certificate} ${key}`,
        `openssl req -x509 -newkey rsa:2048 -nodes -keyout ${key} -out ${certificate} -days 1 -subj /CN=${host} -addext subjectAltName=IP:${host}`,
        [
          `OPENPOST_APP_E2E_BOUNDARY_PORT=${ports.boundary}`,
          `OPENPOST_APP_E2E_SMTP_PORT=${ports.smtp}`,
          `OPENPOST_APP_E2E_MASTODON_PORT=${ports.mastodon}`,
          `OPENPOST_APP_E2E_MASTODON_CERT=${certificate}`,
          `OPENPOST_APP_E2E_MASTODON_KEY=${key}`,
          "bun run scripts/e2e-external-boundaries.ts",
        ].join(" "),
      ].join(" && "),
      url: `http://${host}:${ports.boundary}/health`,
      reuseExistingServer,
      timeout: 30_000,
    },
    {
      cwd: repositoryRoot,
      command: `bun scripts/postcc/paddle-standin.ts ${ports.paddle} ${baseURL} ${secret}`,
      url: `http://${host}:${ports.paddle}/__state`,
      reuseExistingServer,
      timeout: 30_000,
    },
    {
      cwd: repositoryRoot,
      env: {
        OPENPOST_APP_E2E_PLANS: "true",
        OPENPOST_EMAIL_VERIFICATION_REQUIRED: "true",
        OPENPOST_DISABLE_REGISTRATIONS: "false",
        OPENPOST_PORT: String(port),
        OPENPOST_APP_URL: baseURL,
        OPENPOST_PUBLIC_URL: baseURL,
        OPENPOST_DATABASE_URL: e2eDatabaseURL(port),
        OPENPOST_JWT_SECRET: "jjjjjjjjjjjjjjjjjjjjjjjjjjjjjjjj",
        OPENPOST_ENCRYPTION_KEY: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee",
        OPENPOST_DIAGNOSTICS_ENABLED: "false",
        OPENPOST_DIAGNOSTICS_INGEST_ENABLED: "false",
        OPENPOST_TELEMETRY_ENABLED: "false",
        OPENPOST_TRUSTED_PROXY_CIDRS: "127.0.0.1/32,::1/128",
        OPENPOST_EMAIL_PROVIDER: "smtp",
        OPENPOST_EMAIL_FROM: "PostCC <hello@openpost.test>",
        OPENPOST_SMTP_HOST: host,
        OPENPOST_SMTP_PORT: String(ports.smtp),
        OPENPOST_SMTP_TLS_MODE: "none",
        OPENPOST_PADDLE_API_BASE_URL: `http://${host}:${ports.paddle}`,
        OPENPOST_PADDLE_ENVIRONMENT: "sandbox",
        OPENPOST_PADDLE_API_KEY: "pdl_sdbx_e2e",
        OPENPOST_PADDLE_CLIENT_TOKEN: "test_e2e",
        OPENPOST_PADDLE_WEBHOOK_SECRET: secret,
        // A Mastodon server of our own, which takes a real sign-in and real posts.
        OPENPOST_ALLOWED_PRIVATE_CIDRS: "127.0.0.0/8",
        MASTODON_REDIRECT_URI: `${baseURL}/api/v1/accounts/mastodon/callback`,
        MASTODON_SERVERS: JSON.stringify([
          {
            name: "Seaside",
            client_id: "e2e-mastodon-client",
            client_secret: "e2e-mastodon-secret",
            instance_url: `https://${host}:${ports.mastodon}`,
          },
        ]),
        SSL_CERT_FILE: certificate,
        // Enough for YouTube's Connect button; Google itself is never asked.
        OPENPOST_PROVIDER_APPS: JSON.stringify([
          {
            provider: "youtube",
            client_id: "e2e-youtube-client",
            client_secret: "e2e-youtube-secret",
          },
        ]),
      },
      command: [
        `psql "${adminDatabaseURL()}" -X -v ON_ERROR_STOP=1 -q -c "DROP DATABASE IF EXISTS ${databaseName} WITH (FORCE)" -c "CREATE DATABASE ${databaseName}"`,
        ...(serverBinary ? [] : ["bun run build -- frontend"]),
        `cd apps/server && ${serverBinary ? JSON.stringify(serverBinary) : "go run -tags dev ./cmd/openpost"}`,
      ].join(" && "),
      url: baseURL,
      reuseExistingServer,
      timeout: 300_000,
    },
  ],
});
