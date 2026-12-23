// One draft per file: the Media Library's way to start many posts at once.
// Each draft carries one file and goes to the same accounts, each account
// starting from what it chose on its last sent post. The server picks every
// destination's format from the file, as it does for any new post.
import type { components } from '#lib/api/types.js';
import type { LastChoicesByAccount } from '#lib/query/last-choices.ts';

type CreateBody = components['schemas']['CreatePublicationBody'];

/** As many posts as one batch schedule takes, so a batch of drafts can be scheduled in one go. */
export const BATCH_DRAFT_LIMIT = 20;

const TITLE_LIMIT = 120;

export interface BatchDraftFile {
	id: string;
	name: string;
}

export type BatchDraftOutcome<Draft> =
	| { file: BatchDraftFile; status: 'created'; draft: Draft }
	| { file: BatchDraftFile; status: 'failed'; message: string };

/** The file's name without its extension: what tells the drafts apart in the list. */
export function draftTitleFromFilename(name: string): string {
	const trimmed = name.trim();
	const dot = trimmed.lastIndexOf('.');
	const stem = (dot > 0 ? trimmed.slice(0, dot) : trimmed).trim();
	return [...stem].slice(0, TITLE_LIMIT).join('');
}

export function batchDraftBody(
	workspaceId: string,
	file: BatchDraftFile,
	accountIds: string[],
	lastChoices: LastChoicesByAccount,
	fallbackTitle: string
): CreateBody {
	return {
		workspace_id: workspaceId,
		title: draftTitleFromFilename(file.name) || fallbackTitle,
		creation_preset: 'post',
		// The composer's name for a post with one file, whatever the file is.
		content_profile: 'image_post',
		source_text: '',
		metadata: { composer: 'publication', intent: 'post' },
		media: [{ media_id: file.id, role: 'primary' }],
		renditions: accountIds.map((id) => ({
			social_account_id: id,
			settings: { ...lastChoices[id] }
		}))
	};
}

export interface BatchDraftRun<Draft> {
	workspaceId: string;
	files: BatchDraftFile[];
	accountIds: string[];
	lastChoices: LastChoicesByAccount;
	fallbackTitle: string;
	/**
	 * One key per file, kept by the caller across retries, so a lost answer
	 * cannot leave two drafts for the same file.
	 */
	keyFor: (file: BatchDraftFile) => string;
	create: (body: CreateBody, idempotencyKey: string) => Promise<Draft>;
	failureMessage: (cause: unknown) => string;
	onProgress?: (done: number, total: number) => void;
	/** Returns false once the user or Workspace changed; the run then stops. */
	isCurrent?: () => boolean;
}

/**
 * Creates the drafts one after another, in the order given, so they list in
 * that order. One failure does not stop the rest.
 */
export async function createBatchDrafts<Draft>(
	run: BatchDraftRun<Draft>
): Promise<BatchDraftOutcome<Draft>[]> {
	const outcomes: BatchDraftOutcome<Draft>[] = [];
	const isCurrent = run.isCurrent ?? (() => true);
	for (const file of run.files) {
		if (!isCurrent()) break;
		try {
			const body = batchDraftBody(
				run.workspaceId,
				file,
				run.accountIds,
				run.lastChoices,
				run.fallbackTitle
			);
			const draft = await run.create(body, run.keyFor(file));
			outcomes.push({ file, status: 'created', draft });
		} catch (cause) {
			outcomes.push({ file, status: 'failed', message: run.failureMessage(cause) });
		}
		run.onProgress?.(outcomes.length, run.files.length);
	}
	return outcomes;
}
