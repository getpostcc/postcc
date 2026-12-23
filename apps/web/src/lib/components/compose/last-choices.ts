// Starts a new post's accounts from what each chose last time: who can see
// the post, its category and the like. The server decides which settings
// carry over (apps/web/src/lib/query/last-choices.ts).
//
// An account is offered its last choices once per post, when it joins the
// post. Values the author already set win, and a value the author changes or
// clears afterwards stays as the author left it.
import type { LastChoicesByAccount } from '#lib/query/last-choices.ts';
import type { ComposerSettings } from './settings-types.ts';

export function createLastChoiceSeeder() {
	let settled = new Set<string>();

	return {
		/** A new, empty post: every account may be offered its last choices again. */
		reset() {
			settled = new Set();
		},

		/** These accounts' settings were already decided, in a saved post or a recovered copy. */
		settle(accountIds: Iterable<string>) {
			for (const id of accountIds) settled.add(id);
		},

		/**
		 * Fills in last choices for selected accounts that have not been offered
		 * them yet. Returns the new settings, or null when nothing changes.
		 */
		seed(
			selectedAccountIds: readonly string[],
			settingsByAccount: Readonly<Record<string, ComposerSettings>>,
			lastChoices: LastChoicesByAccount
		): Record<string, ComposerSettings> | null {
			let next: Record<string, ComposerSettings> | null = null;
			for (const id of selectedAccountIds) {
				if (settled.has(id)) continue;
				settled.add(id);
				const current = settingsByAccount[id] ?? {};
				const added = Object.entries(lastChoices[id] ?? {}).filter(
					([key]) => current[key] === undefined
				);
				if (added.length === 0) continue;
				next ??= { ...settingsByAccount };
				next[id] = { ...Object.fromEntries(added), ...current };
			}
			return next;
		}
	};
}
