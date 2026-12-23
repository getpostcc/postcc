import { createQuery } from '@tanstack/svelte-query';
import { m } from '#lib/paraglide/messages.js';
import { queryClient } from '#lib/query/client.ts';
import { editorAssistantStatusOptions } from '#lib/query/editor-agent.ts';

/** Reasons that no reader can do anything about, so the assistant is not shown at all. */
export function assistantIsOffered(
	status: { available: boolean; reason?: string } | undefined,
	paidPlansEnabled: boolean
): boolean {
	if (!status || status.reason === 'not_configured') return false;
	return status.reason !== 'paid_plan_required' || paidPlansEnabled;
}

/** Whether an editor lists its assistant. A failed check still does: the panel says to try again. */
export function createAssistantOffer(
	workspace: () => { id: string; paid_plans_enabled?: boolean } | null | undefined
) {
	const status = createQuery(
		() => editorAssistantStatusOptions(workspace()?.id ?? '', m.editor_agent_unavailable()),
		() => queryClient
	);
	return {
		get offered() {
			const current = workspace();
			if (!current?.id) return false;
			return status.isError || assistantIsOffered(status.data, Boolean(current.paid_plans_enabled));
		}
	};
}
