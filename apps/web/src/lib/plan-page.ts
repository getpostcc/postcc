// Where the plan page is, for links to it from outside Settings.
import type { Workspace } from '#lib/api/client.ts';
import { isHostedEdition } from '#lib/hosted-edition.ts';
import { canOpenSettingsTab, ownsAnyOrganization } from '#lib/settings-navigation.ts';

/**
 * The plan page's address when this person can open it: an organization admin
 * on a hosted instance. The page does not exist elsewhere; see
 * routes/settings/+page.svelte.
 */
export function planPageHref(access: {
	instanceAdmin: boolean;
	workspace: Workspace | null;
	workspaceLoading: boolean;
	workspaces: Workspace[];
}): string | undefined {
	return canOpenSettingsTab('plan', {
		instanceAdmin: access.instanceAdmin,
		hostedBilling: isHostedEdition(),
		workspace: access.workspace,
		workspaceLoading: access.workspaceLoading,
		ownsAnyOrganization: ownsAnyOrganization(access.workspaces)
	})
		? '/settings?tab=plan'
		: undefined;
}
