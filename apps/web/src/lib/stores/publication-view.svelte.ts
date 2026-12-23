import { browser } from '$app/env';
import { readLocalStorage, writeLocalStorage } from '#lib/safe-storage.ts';
import { interfaceMode } from '#lib/stores/interface-mode.svelte.ts';

export type PublicationView = 'list' | 'grid' | 'calendar';
export type PublicationListTab = 'all' | 'scheduled' | 'published' | 'failed' | 'drafts';
const storageKey = 'openpost-publication-view';
const listTabStorageKey = 'openpost-publication-list-tab';

export function isPublicationListTab(value: string | null): value is PublicationListTab {
	return (
		value === 'all' ||
		value === 'scheduled' ||
		value === 'published' ||
		value === 'failed' ||
		value === 'drafts'
	);
}

// Until a tab is remembered, the list opens on every post.
function savedListTab(): PublicationListTab {
	if (!browser) return 'all';
	const value = readLocalStorage(listTabStorageKey);
	return isPublicationListTab(value) ? value : 'all';
}

function savedView(): PublicationView {
	if (!browser) return 'list';
	const value = readLocalStorage(storageKey);
	return value === 'calendar' || value === 'grid' ? value : 'list';
}

class PublicationViewPreference {
	current = $state<PublicationView>(savedView());
	listTab = $state<PublicationListTab>(savedListTab());
	/**
	 * The tab the list opens on when the address names none. The short
	 * navigation always opens on every post; the full one returns to the tab
	 * last used.
	 */
	get openingTab(): PublicationListTab {
		return interfaceMode.mode === 'simple' ? 'all' : this.listTab;
	}
	get listHref() {
		const tab = this.openingTab;
		return tab === 'all' ? '/publications' : `/publications?tab=${tab}`;
	}
	get gridHref() {
		return `${this.listHref}${this.listHref.includes('?') ? '&' : '?'}view=grid`;
	}
	get href() {
		return this.current === 'calendar'
			? '/calendar'
			: this.current === 'grid'
				? this.gridHref
				: this.listHref;
	}
	rememberListTab(tab: PublicationListTab) {
		this.listTab = tab;
		writeLocalStorage(listTabStorageKey, tab);
	}
	remember(view: PublicationView) {
		this.current = view;
		writeLocalStorage(storageKey, view);
	}
}

export const publicationView = new PublicationViewPreference();
