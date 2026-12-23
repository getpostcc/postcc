import { describe, expect, it } from 'vitest';
import {
	batchDraftBody,
	createBatchDrafts,
	draftTitleFromFilename,
	type BatchDraftFile
} from './batch-drafts';

const files: BatchDraftFile[] = [
	{ id: 'media-1', name: 'level-12 新关卡.mp4' },
	{ id: 'media-2', name: 'boss-fight.final.MOV' },
	{ id: 'media-3', name: '.hidden' }
];

describe('draftTitleFromFilename', () => {
	it('drops the extension only', () => {
		expect(draftTitleFromFilename('level-12 新关卡.mp4')).toBe('level-12 新关卡');
		expect(draftTitleFromFilename('boss-fight.final.MOV')).toBe('boss-fight.final');
		expect(draftTitleFromFilename('.hidden')).toBe('.hidden');
		expect(draftTitleFromFilename('  clip  ')).toBe('clip');
	});

	it('keeps a long name within the title limit without splitting a character', () => {
		const title = draftTitleFromFilename(`${'关'.repeat(200)}.mp4`);
		expect([...title]).toHaveLength(120);
		expect(title).toBe('关'.repeat(120));
	});
});

describe('batchDraftBody', () => {
	it('gives every chosen account the file and what the account chose last time', () => {
		const body = batchDraftBody(
			'workspace-1',
			files[0],
			['youtube-1', 'tiktok-1'],
			{
				'youtube-1': { privacy: 'unlisted', self_declared_made_for_kids: false },
				other: { x: 'y' }
			},
			'Post'
		);

		expect(body).toMatchObject({
			workspace_id: 'workspace-1',
			title: 'level-12 新关卡',
			source_text: '',
			media: [{ media_id: 'media-1', role: 'primary' }]
		});
		expect(body.renditions).toEqual([
			{
				social_account_id: 'youtube-1',
				settings: { privacy: 'unlisted', self_declared_made_for_kids: false }
			},
			{ social_account_id: 'tiktok-1', settings: {} }
		]);
		// No format is named: the server picks each destination's from the file.
		expect(JSON.stringify(body)).not.toContain('output_profile');
	});

	it('makes a draft for no account at all, to pick accounts later', () => {
		expect(batchDraftBody('workspace-1', files[0], [], {}, 'Post').renditions).toEqual([]);
	});

	it('falls back to a generic title for a nameless file', () => {
		expect(batchDraftBody('workspace-1', { id: 'm', name: '  ' }, [], {}, 'Post').title).toBe(
			'Post'
		);
	});
});

describe('createBatchDrafts', () => {
	const draft = (id: string) => ({ id });

	it('creates one draft per file in order, each under its own key, and carries on after a failure', async () => {
		const calls: Array<{ title: string; key: string }> = [];
		const progress: string[] = [];

		const outcomes = await createBatchDrafts({
			workspaceId: 'workspace-1',
			files,
			accountIds: ['youtube-1'],
			lastChoices: {},
			fallbackTitle: 'Post',
			keyFor: (file) => `key-${file.id}`,
			create: async (body, key) => {
				calls.push({ title: body.title, key });
				if (body.title === 'boss-fight.final') throw new Error('offline');
				return draft(`draft-${calls.length}`);
			},
			failureMessage: (cause) => `failed: ${cause instanceof Error ? cause.message : ''}`,
			onProgress: (done, total) => progress.push(`${done}/${total}`)
		});

		expect(calls).toEqual([
			{ title: 'level-12 新关卡', key: 'key-media-1' },
			{ title: 'boss-fight.final', key: 'key-media-2' },
			{ title: '.hidden', key: 'key-media-3' }
		]);
		expect(outcomes.map((outcome) => outcome.status)).toEqual(['created', 'failed', 'created']);
		expect(outcomes[1]).toEqual({ file: files[1], status: 'failed', message: 'failed: offline' });
		expect(progress).toEqual(['1/3', '2/3', '3/3']);
	});

	it('stops when the user or Workspace changed', async () => {
		let created = 0;
		const outcomes = await createBatchDrafts({
			workspaceId: 'workspace-1',
			files,
			accountIds: [],
			lastChoices: {},
			fallbackTitle: 'Post',
			keyFor: (file) => file.id,
			create: async () => draft(`draft-${++created}`),
			failureMessage: () => 'failed',
			isCurrent: () => created < 1
		});

		expect(outcomes).toHaveLength(1);
	});
});
