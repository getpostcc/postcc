import { captureClientException } from '@openpost/telemetry';
import { createContext } from 'svelte';
import { m } from '#lib/paraglide/messages.js';
import { showToast } from '#lib/toast.ts';

const [getRefresh, setPartRefresh] = createContext<() => void>();

/** A page with work on it says how a refresh comes back to that work. */
export { setPartRefresh };

/** How to refresh from here. Call it while a component initializes. */
export function partRefresh(): () => void {
	try {
		return getRefresh();
	} catch {
		return () => window.location.reload();
	}
}

/**
 * Says that a part of the page could not be loaded, with the way out. It happens
 * offline, and when an update replaced the files this open page still asks for:
 * a refresh brings the current version.
 */
export function reportPartLoadFailure(cause: unknown, boundary: string, refresh: () => void): void {
	captureClientException(cause, { error_boundary: boundary });
	showToast(m.page_part_load_failed(), 'error', {
		id: 'page-part-load-failed',
		duration: 10_000,
		actionLabel: m.common_refresh(),
		onAction: refresh
	});
}
