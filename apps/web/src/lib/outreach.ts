import { createQuery } from '@tanstack/svelte-query';
import { authConfigurationQueryOptions } from '@openpost/query-catalog';
import { authQueryAPI } from '#lib/query/auth.ts';
import { queryClient } from '#lib/query/client.ts';

/**
 * Whether this server contacts people on its own: finds and follows them, sends
 * private messages, and answers comments nobody looked at first. The hosted
 * service does not, so the entries are left out; the server refuses them too.
 */
export function createOutreach() {
	const configuration = createQuery(
		() => authConfigurationQueryOptions(authQueryAPI),
		() => queryClient
	);
	return {
		get pending() {
			return configuration.isPending;
		},
		get offered() {
			return configuration.data?.outreach_enabled === true;
		},
		/** Known not to be offered; false until the server has answered. */
		get off() {
			return configuration.data?.outreach_enabled === false;
		}
	};
}
