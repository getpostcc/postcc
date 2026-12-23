// What each connected account chose on its last sent or scheduled post. The
// server answers from stored posts and decides which settings carry over
// (apps/server/internal/services/lastchoices).
import { client } from '#lib/api/client.ts';
import { m } from '#lib/paraglide/messages.js';
import { queryGET } from '#lib/query/transport.ts';

/** One option or a switch per setting, keyed by account ID. */
export type LastChoicesByAccount = Record<string, Record<string, string | boolean>>;

export const lastChoicesKey = (workspaceId: string) =>
	['account-last-choices', workspaceId] as const;

export function lastChoicesQuery(workspaceId: string, enabled: boolean) {
	return {
		queryKey: lastChoicesKey(workspaceId),
		enabled: enabled && Boolean(workspaceId),
		// The answer changes whenever a post goes out, so each new post asks again.
		staleTime: 0,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<LastChoicesByAccount> => {
			const { data } = await queryGET({
				signal,
				fallback: m.workspace_load_failed(),
				request: (requestSignal) =>
					client.GET('/workspaces/{id}/account-last-choices', {
						params: { path: { id: workspaceId } },
						signal: requestSignal
					})
			});
			const byAccount: LastChoicesByAccount = {};
			for (const account of data.accounts ?? []) {
				const choices: Record<string, string | boolean> = {};
				for (const [key, value] of Object.entries(account.settings)) {
					if (String(value) === value || Boolean(value) === value) choices[key] = value;
				}
				byAccount[account.social_account_id] = choices;
			}
			return byAccount;
		}
	};
}
