import type { Workspace } from '#lib/api/client.ts';

export const DEFAULT_WORKSPACE_COLOR = '#2563eb';

export function workspaceColor(
	workspace: Pick<Workspace, 'id'> & { color?: string | null }
): string {
	const color = workspace.color?.trim().toLowerCase() ?? '';
	return /^#[0-9a-f]{6}$/.test(color) ? color : DEFAULT_WORKSPACE_COLOR;
}
