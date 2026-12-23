import { preloadCode } from '$app/navigation';
import { captureClientException } from '@openpost/telemetry';
import { previewColumnQuery } from '#lib/composer/preview-column.ts';
import { sidebarPreferences } from '#lib/stores/sidebar-preferences.svelte.ts';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

/**
 * The publish page is the largest page of the app, so its files load when
 * somebody is about to write, never with a page that can only lead there.
 */
export async function loadComposer() {
	// The preview reports its own failure where it is shown.
	if (window.matchMedia(`(${previewColumnQuery})`).matches) {
		void import('@openpost/social-preview').catch(() => undefined);
	}
	try {
		return await import('#lib/components/composer.ts');
	} catch (error) {
		captureClientException(error, { error_boundary: 'composer' });
		throw error;
	}
}

/**
 * Fetches the publish page ahead of time, with the small file of its address, so that opening it
 * asks the server for nothing but the account's data. The page itself says so when it cannot load.
 */
export function preloadComposer(): void {
	void Promise.all([preloadCode('/'), loadComposer()]).catch(() => undefined);
}

/**
 * For an address about to open, when it shows the publish page. It runs before the session and the
 * team have loaded, when a team this device remembers is the only sign of somebody who can write.
 * A visitor never asks for the files.
 */
export function preloadComposerFor(url: URL): void {
	const team = workspaceCtx.currentWorkspace;
	if (!(team ? team.can_edit : workspaceCtx.preferredWorkspaceID())) return;
	const showsComposer =
		url.pathname === '/'
			? sidebarPreferences.shouldOpenComposer(url.search !== '')
			: url.pathname.startsWith('/publications/');
	if (showsComposer) void loadComposer().catch(() => undefined);
}

/** Attach to a control that opens the publish page: a mouse, finger or Tab reaching it fetches the files. */
export function composerIntent(control: HTMLElement): () => void {
	control.addEventListener('pointerenter', preloadComposer);
	control.addEventListener('focus', preloadComposer);
	return () => {
		control.removeEventListener('pointerenter', preloadComposer);
		control.removeEventListener('focus', preloadComposer);
	};
}

/** The person asked the browser to save data. Safari and Firefox do not say, so there nobody did. */
function savesData(): boolean {
	if (!('connection' in navigator)) return false;
	const { connection } = navigator;
	return connection instanceof Object && 'saveData' in connection && connection.saveData === true;
}

/**
 * For a page people usually write from: fetches the files once it has nothing else to do.
 * Returns the way to call it off.
 */
export function preloadComposerWhenIdle(): () => void {
	if (savesData()) return () => undefined;
	// Safari has no idle callback.
	if (!globalThis.requestIdleCallback) {
		const timer = setTimeout(preloadComposer, 1000);
		return () => clearTimeout(timer);
	}
	const id = globalThis.requestIdleCallback(preloadComposer, { timeout: 3000 });
	return () => globalThis.cancelIdleCallback(id);
}
