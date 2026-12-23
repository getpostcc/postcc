import { readLocalStorage, writeLocalStorage } from '#lib/safe-storage.ts';

// Whether the first-run tasks still show for a Workspace on this device.
// 'active' once unfinished steps were shown, 'done' after the person closed
// them or they were already complete when first seen.
type Stage = 'active' | 'done';

const storageKey = (workspaceId: string) => `postcc-getting-started:${workspaceId}`;
const collapsedKey = (workspaceId: string) => `postcc-getting-started-collapsed:${workspaceId}`;

class GettingStartedStages {
	#stages = $state<Record<string, Stage | undefined>>({});
	#collapsed = $state<Record<string, boolean | undefined>>({});

	stage(workspaceId: string): Stage | undefined {
		if (!(workspaceId in this.#stages)) {
			const stored = readLocalStorage(storageKey(workspaceId));
			return stored === 'active' || stored === 'done' ? stored : undefined;
		}
		return this.#stages[workspaceId];
	}

	set(workspaceId: string, stage: Stage) {
		this.#stages[workspaceId] = stage;
		writeLocalStorage(storageKey(workspaceId), stage);
	}

	/**
	 * Whether the person folded the tasks away to see the rest of Home, or
	 * nothing when they never chose.
	 */
	collapsed(workspaceId: string): boolean | undefined {
		const chosen = this.#collapsed[workspaceId];
		if (chosen !== undefined) return chosen;
		const stored = readLocalStorage(collapsedKey(workspaceId));
		return stored === '1' ? true : stored === '0' ? false : undefined;
	}

	setCollapsed(workspaceId: string, collapsed: boolean) {
		this.#collapsed[workspaceId] = collapsed;
		writeLocalStorage(collapsedKey(workspaceId), collapsed ? '1' : '0');
	}
}

export const gettingStartedStages = new GettingStartedStages();
