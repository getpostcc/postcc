import { client } from '#lib/api/client.ts';
import { queryClient } from './client';
import { queryGET } from './transport';
import {
	captureQueryMutationSession,
	queryMutationSessionIsCurrent,
	isSessionUnauthorized,
	settleQueryUnauthorized
} from './authorization-boundary';
import {
	savedRepliesQueryOptions,
	savedReplyQueryKey,
	type SavedReply,
	type SavedReplyQueryAPI
} from '@openpost/query-catalog';
import { throwIfProblem } from './run-mutation';
import { m } from '#lib/paraglide/messages.js';

const api: SavedReplyQueryAPI = {
	async listSavedReplies(workspaceId, signal) {
		const { data } = await queryGET({
			signal,
			fallback: m.quick_replies_load_failed(),
			request: async (requestSignal) => {
				const result = await client.GET('/workspaces/{workspace_id}/saved-replies', {
					params: { path: { workspace_id: workspaceId } },
					signal: requestSignal
				});
				return { ...result, data: result.error ? undefined : (result.data ?? []) };
			}
		});
		return data;
	}
};

export const savedRepliesQuery = (workspaceId: string) =>
	savedRepliesQueryOptions(api, workspaceId);

export async function saveSavedReply(
	workspaceId: string,
	reply: { id?: string; title: string; body: string }
): Promise<SavedReply> {
	const session = captureQueryMutationSession();
	const { data, error, response } = await client.POST('/workspaces/{workspace_id}/saved-replies', {
		params: { path: { workspace_id: workspaceId } },
		body: reply
	});
	if (isSessionUnauthorized(response)) settleQueryUnauthorized(session.authorizationIdentity);
	if (!queryMutationSessionIsCurrent(session)) throw new Error(m.quick_replies_save_failed());
	throwIfProblem({ error, response }, m.quick_replies_save_failed());
	if (!data) throw new Error(m.quick_replies_save_failed());
	await queryClient.cancelQueries({ queryKey: savedReplyQueryKey(workspaceId), exact: true });
	if (!queryMutationSessionIsCurrent(session)) throw new Error(m.quick_replies_save_failed());
	// The saved reply shows at once; the server then gives the list its order by name.
	queryClient.setQueryData<SavedReply[]>(savedReplyQueryKey(workspaceId), (entries) =>
		(entries ?? []).some((entry) => entry.id === data.id)
			? (entries ?? []).map((entry) => (entry.id === data.id ? data : entry))
			: [...(entries ?? []), data]
	);
	void queryClient.invalidateQueries({ queryKey: savedReplyQueryKey(workspaceId), exact: true });
	return data;
}

export async function deleteSavedReply(workspaceId: string, id: string) {
	const session = captureQueryMutationSession();
	const { error, response } = await client.DELETE('/workspaces/{workspace_id}/saved-replies/{id}', {
		params: { path: { workspace_id: workspaceId, id } }
	});
	if (isSessionUnauthorized(response)) settleQueryUnauthorized(session.authorizationIdentity);
	// A reply someone else already deleted is gone, which is what was asked for.
	if (!queryMutationSessionIsCurrent(session) || (error && response.status !== 404))
		throw new Error(m.quick_replies_delete_failed());
	await queryClient.cancelQueries({ queryKey: savedReplyQueryKey(workspaceId), exact: true });
	if (!queryMutationSessionIsCurrent(session)) throw new Error(m.quick_replies_delete_failed());
	queryClient.setQueryData<SavedReply[]>(savedReplyQueryKey(workspaceId), (entries) =>
		(entries ?? []).filter((entry) => entry.id !== id)
	);
}
