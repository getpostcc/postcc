// What waits for a plan lives in the page. A bank's check or a phone short of
// memory can load the page anew between paying and the plan running, so a post
// that waits is noted for this tab as well, and resumeKeptSend (checkout.ts)
// sends it once the plan runs. Only posts: they carry an Idempotency-Key, so
// sending one again never publishes it twice.
import { captureQueryAuthorizationIdentity } from '#lib/query/authorization-boundary.ts';

const STORE = 'openpost:post-waiting-for-plan';
const KEEP_FOR = 60 * 60_000;

export interface KeptSend {
	/** The checkout that has to be paid first. */
	attemptId: string;
	workspaceId: string;
	userId: string;
	publicationId: string;
	kind: 'now' | 'schedule';
	key: string;
	revision: number;
	until: number;
}

function store(): Storage | undefined {
	try {
		return globalThis.sessionStorage;
	} catch {
		return undefined;
	}
}

export function keepSend(send: Omit<KeptSend, 'userId' | 'until'>): void {
	const userId = captureQueryAuthorizationIdentity()?.userID;
	if (!userId) return;
	const kept: KeptSend = { ...send, userId, until: Date.now() + KEEP_FOR };
	try {
		store()?.setItem(STORE, JSON.stringify(kept));
	} catch {
		// A full or closed store only means the post stays a draft after a reload.
	}
}

/** What the person signed in now still waits for, or nothing. */
export function keptSend(): KeptSend | undefined {
	try {
		const kept: KeptSend | null = JSON.parse(store()?.getItem(STORE) ?? 'null');
		const userId = captureQueryAuthorizationIdentity()?.userID;
		if (kept && kept.userId === userId && kept.until > Date.now()) return kept;
	} catch {
		// Not ours to read.
	}
	return undefined;
}

export function forgetSend(): void {
	try {
		store()?.removeItem(STORE);
	} catch {
		// Nothing was kept.
	}
}
