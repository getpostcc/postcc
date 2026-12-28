// The payment provider's own pages, where a customer changes the card, reads
// invoices or edits the billing details.
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { apiProblem } from '#lib/errors.ts';

export type PortalPurpose = components['schemas']['CreateBillingPortalInputBody']['purpose'];

/** Leaves for the customer's page. It leads back here when the customer is done. */
export async function openPortal(workspaceId: string, purpose: PortalPurpose): Promise<void> {
	const result = await client.POST('/billing/portal', {
		body: { workspace_id: workspaceId, purpose }
	});
	if (result.error || !result.data?.url) throw apiProblem(result);
	window.location.assign(result.data.url);
}
