import { client } from '#lib/api/client.ts';
import { queryClient } from './client';
import { queryGET } from './transport';
import {
	captureQueryMutationSession,
	queryMutationSessionIsCurrent,
	isSessionUnauthorized,
	settleQueryUnauthorized,
	type QueryMutationSession
} from './authorization-boundary';
import { throwIfProblem } from './run-mutation';
import {
	workspaceWebhookDeliveriesQueryOptions,
	workspaceWebhookQueryKeys,
	workspaceWebhooksQueryOptions,
	type WorkspaceWebhook,
	type WorkspaceWebhookQueryAPI
} from '@openpost/query-catalog';
import { m } from '#lib/paraglide/messages.js';

const api: WorkspaceWebhookQueryAPI = {
	async listWorkspaceWebhooks(workspaceId, signal) {
		const { data } = await queryGET({
			signal,
			fallback: m.webhooks_load_failed(),
			request: (requestSignal) =>
				client.GET('/workspaces/{workspace_id}/webhooks', {
					params: { path: { workspace_id: workspaceId } },
					signal: requestSignal
				})
		});
		return {
			webhooks: (data.webhooks ?? []).map((webhook) => ({
				...webhook,
				event_types: webhook.event_types ?? []
			})),
			eventTypes: data.event_types ?? [],
			limit: data.limit
		};
	},
	async listWorkspaceWebhookDeliveries(workspaceId, signal) {
		const { data } = await queryGET({
			signal,
			fallback: m.webhooks_load_failed(),
			request: async (requestSignal) => {
				const result = await client.GET('/workspaces/{workspace_id}/webhooks/deliveries', {
					params: { path: { workspace_id: workspaceId }, query: { limit: 10 } },
					signal: requestSignal
				});
				return { ...result, data: result.error ? undefined : (result.data ?? []) };
			}
		});
		return data;
	}
};

export const workspaceWebhooksQuery = (workspaceId: string) =>
	workspaceWebhooksQueryOptions(api, workspaceId);
export const workspaceWebhookDeliveriesQuery = (workspaceId: string) =>
	workspaceWebhookDeliveriesQueryOptions(api, workspaceId);

/** Ends a mutation whose answer arrived for another person or after sign-out. */
function settle(session: QueryMutationSession, response: Response, fallback: string) {
	if (isSessionUnauthorized(response)) settleQueryUnauthorized(session.authorizationIdentity);
	if (!queryMutationSessionIsCurrent(session)) throw new Error(fallback);
}

const refreshWebhooks = (workspaceId: string) =>
	queryClient.invalidateQueries({ queryKey: workspaceWebhookQueryKeys.list(workspaceId) });
export const refreshWebhookDeliveries = (workspaceId: string) =>
	queryClient.invalidateQueries({ queryKey: workspaceWebhookQueryKeys.deliveries(workspaceId) });

/** Adds a webhook. The signing secret in the answer is shown once and kept nowhere. */
export async function createWorkspaceWebhook(
	workspaceId: string,
	url: string,
	eventTypes: string[]
): Promise<{ webhook: WorkspaceWebhook; signingSecret: string }> {
	const session = captureQueryMutationSession();
	const { data, error, response } = await client.POST('/workspaces/{workspace_id}/webhooks', {
		params: { path: { workspace_id: workspaceId } },
		body: { url, event_types: eventTypes }
	});
	settle(session, response, m.webhooks_save_failed());
	throwIfProblem({ error, response }, m.webhooks_save_failed());
	if (!data) throw new Error(m.webhooks_save_failed());
	await refreshWebhooks(workspaceId);
	return {
		webhook: { ...data.webhook, event_types: data.webhook.event_types ?? [] },
		signingSecret: data.signing_secret
	};
}

export async function deleteWorkspaceWebhook(workspaceId: string, id: string) {
	const session = captureQueryMutationSession();
	const { error, response } = await client.DELETE('/workspaces/{workspace_id}/webhooks/{id}', {
		params: { path: { workspace_id: workspaceId, id } }
	});
	settle(session, response, m.webhooks_delete_failed());
	// A webhook another admin already deleted is gone, which is what was asked for.
	if (response.status !== 404) throwIfProblem({ error, response }, m.webhooks_delete_failed());
	await Promise.all([refreshWebhooks(workspaceId), refreshWebhookDeliveries(workspaceId)]);
}

export async function testWorkspaceWebhook(workspaceId: string, id: string) {
	const session = captureQueryMutationSession();
	const { error, response } = await client.POST('/workspaces/{workspace_id}/webhooks/{id}/test', {
		params: { path: { workspace_id: workspaceId, id } }
	});
	settle(session, response, m.webhooks_test_failed());
	throwIfProblem({ error, response }, m.webhooks_test_failed());
	await refreshWebhookDeliveries(workspaceId);
}
