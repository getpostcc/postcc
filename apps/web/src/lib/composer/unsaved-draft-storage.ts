import { clear, createStore, del, get, promisifyRequest, set } from 'idb-keyval';
import { z } from 'zod';

// Composer text the server has not confirmed yet, kept on this device so a
// reload, a lost session or a closed tab never loses typing. A record is
// written before each save and removed once that save is confirmed.
const retentionMS = 7 * 24 * 60 * 60 * 1000;

const segmentSchema = z.object({
	key: z.string(),
	content: z.string(),
	mediaIds: z.array(z.string()).default([])
});
const recordSchema = z.object({
	actor: z.string(),
	workspace: z.string(),
	publicationId: z.string(),
	revision: z.number().optional(),
	segments: z.array(segmentSchema).min(1),
	savedAt: z.number()
});
export type UnsavedDraft = z.infer<typeof recordSchema>;

let store: ReturnType<typeof createStore> | undefined;
function draftStore() {
	return (store ??= createStore('openpost-unsaved-drafts', 'drafts'));
}

function draftKey(actor: string, workspace: string, publicationId: string) {
	return `${actor}:${workspace}:${publicationId || 'new'}`;
}

/** Best effort: private windows and blocked storage simply skip the backup. */
export async function writeUnsavedDraft(draft: Omit<UnsavedDraft, 'savedAt'>): Promise<void> {
	if (!draft.actor || !draft.workspace) return;
	try {
		await set(
			draftKey(draft.actor, draft.workspace, draft.publicationId),
			{ ...draft, savedAt: Date.now() },
			draftStore()
		);
	} catch {
		// The in-memory draft and the server save still apply.
	}
}

export async function readUnsavedDraft(
	actor: string,
	workspace: string,
	publicationId: string
): Promise<UnsavedDraft | null> {
	if (!actor || !workspace) return null;
	const key = draftKey(actor, workspace, publicationId);
	try {
		const parsed = recordSchema.safeParse(await get(key, draftStore()));
		if (!parsed.success || parsed.data.savedAt + retentionMS < Date.now()) {
			await del(key, draftStore());
			return null;
		}
		const record = parsed.data;
		if (record.actor !== actor || record.workspace !== workspace) return null;
		return record;
	} catch {
		return null;
	}
}

export async function removeUnsavedDraft(
	actor: string,
	workspace: string,
	publicationId: string
): Promise<void> {
	if (!actor || !workspace) return;
	try {
		await del(draftKey(actor, workspace, publicationId), draftStore());
	} catch {
		// Nothing to remove when storage is unavailable.
	}
}

/**
 * Removes the backup of a new post once the server has it. Another new post may
 * have been started since and use the same slot, so only a backup that holds one
 * of the saved post's own segments goes.
 */
export async function removeCreatedDraft(
	actor: string,
	workspace: string,
	segmentKeys: string[]
): Promise<void> {
	if (!actor || !workspace) return;
	const key = draftKey(actor, workspace, '');
	try {
		await draftStore()('readwrite', async (records) => {
			const record = recordSchema.safeParse(await promisifyRequest(records.get(key)));
			if (
				record.success &&
				!record.data.segments.some((segment) => segmentKeys.includes(segment.key))
			)
				return;
			await promisifyRequest(records.delete(key));
		});
	} catch {
		// Nothing to remove when storage is unavailable.
	}
}

type StoredSegment = {
	body: string;
	position: number;
	media?: Array<{ id: string }> | null;
};

/**
 * Whether a stored post holds exactly this backup. The answer to a save can get
 * lost, as when a phone ends the page it was sent from: the server has the post,
 * the device still has the backup.
 */
export function draftWasStored(
	draft: Pick<UnsavedDraft, 'segments'>,
	posts: Array<{ segments?: StoredSegment[] | null }>
): boolean {
	return posts.some((post) => {
		const stored = [...(post.segments ?? [])].sort((a, b) => a.position - b.position);
		return (
			stored.length === draft.segments.length &&
			draft.segments.every(
				(segment, index) =>
					segment.content.trim() === stored[index].body.trim() &&
					segment.mediaIds.join() === (stored[index].media ?? []).map(({ id }) => id).join()
			)
		);
	});
}

// Saves that create a post and have no answer yet. A new page must not take
// their backup for text that was never saved.
const creations = new Set<Promise<unknown>>();

export function trackDraftCreation<T>(creation: Promise<T>): Promise<T> {
	creations.add(creation);
	const done = () => creations.delete(creation);
	creation.then(done, done);
	return creation;
}

/** Resolves when every creating save has its answer; null when none is running. */
export function draftCreationsSettled(): Promise<void> | null {
	return creations.size ? Promise.allSettled(creations).then(() => undefined) : null;
}

/** Signing out removes every unsaved draft kept on this device. */
export async function purgeUnsavedDrafts(): Promise<void> {
	try {
		await clear(draftStore());
	} catch {
		// Storage unavailable: nothing was kept.
	}
}
