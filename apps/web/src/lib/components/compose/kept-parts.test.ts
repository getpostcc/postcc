import { describe, expect, it } from 'vitest';
import { parseComposerHandoffPayload } from '#lib/composer/handoff-payload.ts';
import { withoutPost, type PostItem, type VariantPost } from './draft-utils';
import {
	buildComposerPublicationPayload,
	hydrateCanonicalPublication,
	type HydrateCanonicalPublicationInput
} from './publication-codec';

type Publication = HydrateCanonicalPublicationInput['publication'];
type Row = NonNullable<NonNullable<Publication['renditions']>[number]['segments']>[number];
type RowInput = Partial<Row> & Pick<Row, 'publication_segment_id' | 'body'>;

const photo: NonNullable<Row['media']>[number] = {
	id: 'photo-1',
	role: 'attachment',
	mime_type: 'image/png',
	alt_text: 'A pier',
	analysis_status: '',
	aspect_ratio: '',
	dominant_type: '',
	duration_ms: 0,
	frame_rate: 0,
	height: 1,
	width: 1,
	original_filename: 'pier.png',
	public_url_ready: true,
	public_url_status: 200,
	size: 1,
	url: 'https://media.example/pier.png'
};

/** A row the account wrote itself: `own`. `kept` is its own text of a part that is gone. */
function row(publication_segment_id: string, body: string, wrote?: 'own' | 'kept'): RowInput {
	const input: RowInput = { publication_segment_id, body };
	if (wrote) input.body_override = body;
	if (wrote === 'kept') input.part_removed = true;
	return input;
}

function open(parts: string[], rows: RowInput[]) {
	const posts: PostItem[] = parts.map((content, index) => ({
		key: `seg-${index + 1}`,
		content,
		mediaIds: []
	}));
	const publication: Publication = {
		id: 'pub-1',
		revision: 2,
		repost_override: { mode: 'inherit' },
		metadata: {},
		segments: posts.map((post, position) => ({
			id: post.key,
			position,
			body: post.content,
			title: '',
			description: '',
			media: [],
			settings: {}
		})),
		renditions: [
			{
				id: 'ren-1',
				publication_id: 'pub-1',
				social_account_id: 'x-1',
				platform: 'x',
				target_key: 'x',
				profile: 'thread',
				output_profile: 'x.thread',
				format_locked: false,
				status: 'draft',
				error_retryable: false,
				body: rows[0].body,
				title: '',
				description: '',
				settings: {},
				media: [],
				segments: rows.map((input, position) => ({
					id: `row-${position + 1}`,
					position,
					status: 'draft',
					error_retryable: false,
					title: '',
					description: '',
					media_inherited: input.body_override === undefined,
					settings: {},
					media: [],
					...input
				}))
			}
		]
	};
	const hydrated = hydrateCanonicalPublication({
		publication,
		posts,
		existingVariants: new Map(),
		mediaAltTexts: new Map()
	});
	return { posts, hydrated };
}

function save({ posts, hydrated }: ReturnType<typeof open>) {
	const variant = (postKey: string) => hydrated.variants.get('x-1')?.[postKey];
	const payload = buildComposerPublicationPayload({
		targetPublicationID: 'pub-1',
		mode: 'thread',
		workspaceId: 'ws-1',
		selectedAccounts: [{ id: 'x-1', platform: 'x', account_username: 'postcc' }],
		posts,
		linkUrl: '',
		socialSetId: '',
		requestedOutputProfiles: {},
		formatLockedByAccount: {},
		scheduleOverridesByAccount: {},
		settingsByAccount: {},
		segmentSettingsByPost: hydrated.segmentSettingsByPost,
		mediaSettingsByAccount: {},
		captionMentionsByAccount: {},
		variants: hydrated.variants,
		capabilities: [],
		resolvedCapabilities: {},
		mediaMimeTypes: new Map(),
		mediaAltTexts: new Map(),
		aiAppliedStrategies: [],
		aiAttachmentRequirements: {},
		settingsForAccount: () => ({}),
		getVariantContent: (_, postKey) =>
			variant(postKey)?.contentInherited === false ? variant(postKey)!.content : null,
		getVariantMediaIds: (_, postKey) =>
			variant(postKey)?.mediaInherited === false ? variant(postKey)!.mediaIds : null,
		nativeDescriptionKey: () => undefined,
		joinedDescriptionKey: () => undefined,
		authoredJoinedBody: () => ''
	});
	const ids = payload.segments.map((segment) => segment.id);
	// The server guesses about a row that does not say it.
	for (const row of payload.renditions[0].segments) expect(row.part_removed).toBeTypeOf('boolean');
	return payload.renditions[0].segments.map((segment) => ({
		...segment,
		part: ids.indexOf(segment.publication_segment_id) + 1
	}));
}

const saved = (opened: ReturnType<typeof open>) =>
	save(opened).map(({ part, body, body_override }) => [part, body, body_override]);

const marked = (opened: ReturnType<typeof open>) =>
	save(opened).flatMap((segment) => (segment.part_removed ? [segment.body] : []));

describe('text an account kept of a part that is gone', () => {
	it('stays between the parts and is not the first comment', () => {
		const opened = open(
			['One', 'Three'],
			[row('seg-1', 'One'), row('seg-1', 'Two, mine', 'kept'), row('seg-2', 'Three')]
		);
		const variants = opened.hydrated.variants.get('x-1');
		expect(opened.hydrated.segmentSettingsByPost['seg-1']['x-1'].first_comment).toBeUndefined();
		expect(variants?.['seg-1']).toMatchObject({ content: 'One', contentInherited: true });
		expect(variants?.['seg-2']).toMatchObject({
			contentInherited: true,
			kept: [{ id: 'row-2', body: 'Two, mine' }]
		});
		expect(saved(opened)).toEqual([
			[1, 'One', undefined],
			[1, 'Two, mine', 'Two, mine'],
			[2, 'Three', undefined]
		]);
	});

	it('stays above the first part, which still shares its text', () => {
		const opened = open(
			['Two', 'Three'],
			[row('seg-1', 'One, mine', 'kept'), row('seg-1', 'Two'), row('seg-2', 'Three')]
		);
		expect(opened.hydrated.variants.get('x-1')?.['seg-1']).toMatchObject({
			content: 'Two',
			contentInherited: true,
			kept: [{ body: 'One, mine' }]
		});
		expect(saved(opened)).toEqual([
			[1, 'One, mine', 'One, mine'],
			[1, 'Two', undefined],
			[2, 'Three', undefined]
		]);
	});

	it('leaves the first comment below the last part', () => {
		const opened = open(
			['One', 'Three'],
			[
				row('seg-1', 'One'),
				row('seg-1', 'Two, mine', 'kept'),
				row('seg-2', 'Three'),
				row('seg-1', 'More in the comments', 'own')
			]
		);
		expect(opened.hydrated.segmentSettingsByPost['seg-1']['x-1'].first_comment).toBe(
			'More in the comments'
		);
		expect(saved(opened)).toEqual([
			[1, 'One', undefined],
			[1, 'Two, mine', 'Two, mine'],
			[2, 'Three', undefined],
			[1, 'More in the comments', undefined]
		]);
		expect(marked(opened)).toEqual(['Two, mine']);
	});

	it('is not taken for the part it stands with, whoever comes first', () => {
		const opened = open(
			['Two', 'Three'],
			[row('seg-1', 'One, mine', 'kept'), row('seg-1', 'Two, mine', 'own'), row('seg-2', 'Three')]
		);
		expect(opened.hydrated.variants.get('x-1')?.['seg-1']).toMatchObject({
			content: 'Two, mine',
			contentInherited: false,
			kept: [{ body: 'One, mine' }]
		});
		expect(saved(opened)).toEqual([
			[1, 'One, mine', 'One, mine'],
			[1, 'Two, mine', 'Two, mine'],
			[2, 'Three', undefined]
		]);
		expect(marked(opened)).toEqual(['One, mine']);
	});

	it('stays below the last part and is not the first comment', () => {
		const opened = open(
			['One', 'Two'],
			[row('seg-1', 'One'), row('seg-2', 'Two'), row('seg-2', 'Three, mine', 'kept')]
		);
		expect(opened.hydrated.segmentSettingsByPost['seg-2']['x-1'].first_comment).toBeUndefined();
		expect(saved(opened)).toEqual([
			[1, 'One', undefined],
			[2, 'Two', undefined],
			[2, 'Three, mine', 'Three, mine']
		]);
		expect(marked(opened)).toEqual(['Three, mine']);
	});

	it('can be all the account has', () => {
		const opened = open(['One', 'Three'], [row('seg-1', 'Two, mine', 'kept')]);
		expect(opened.hydrated.variants.get('x-1')).toMatchObject({
			'seg-1': { content: 'One', contentInherited: true, kept: [{ body: 'Two, mine' }] },
			'seg-2': { content: 'Three', contentInherited: true }
		});
		expect(marked(opened)).toEqual(['Two, mine']);
	});

	it('is told from text the account added between the parts', () => {
		const opened = open(
			['One', 'Two'],
			[row('seg-1', 'One'), row('seg-1', 'One more thing', 'own'), row('seg-2', 'Two')]
		);
		expect(opened.hydrated.variants.get('x-1')?.['seg-2'].kept).toMatchObject([
			{ body: 'One more thing', added: true }
		]);
		expect(marked(opened)).toEqual([]);

		// Now it stands above the first part, where only the mark keeps it from being that part.
		opened.hydrated.variants = withoutPost(opened.hydrated.variants, opened.posts, 'seg-1');
		opened.posts = opened.posts.slice(1);
		expect(saved(opened)).toEqual([
			[1, 'One more thing', 'One more thing'],
			[1, 'Two', undefined]
		]);
		expect(marked(opened)).toEqual(['One more thing']);
	});

	it('loses neither pictures nor text below the last part', () => {
		const opened = open(
			['One'],
			[
				row('seg-1', 'One'),
				{ ...row('seg-1', 'Two, mine', 'kept'), media: [photo] },
				row('seg-1', 'Three, mine', 'kept'),
				row('seg-1', 'More in the comments', 'own')
			]
		);
		expect(saved(opened)).toEqual([
			[1, 'One', undefined],
			[1, 'Two, mine', 'Two, mine'],
			[1, 'Three, mine', 'Three, mine'],
			[1, 'More in the comments', undefined]
		]);
		expect(save(opened)[1]).toMatchObject({
			media_inherited: false,
			media: [{ media_id: 'photo-1', role: 'attachment', alt_text: 'A pier' }]
		});
	});

	it('keeps what else the account set for it', () => {
		const settings: Row['settings'] = {
			mentions: { version: 1, spans: [] },
			reply_control: 'following'
		};
		const opened = open(
			['One', 'Three'],
			[
				row('seg-1', 'One'),
				{ ...row('seg-1', 'Two, mine', 'kept'), title: 'Pier', url: 'https://a.example', settings },
				row('seg-2', 'Three')
			]
		);
		expect(save(opened)[1]).toMatchObject({
			title: 'Pier',
			title_override: 'Pier',
			description_override: '',
			url_override: 'https://a.example',
			settings
		});
	});

	it('moves to a part that stays when its own is taken out here', () => {
		const opened = open(
			['One', 'Three', 'Four'],
			[
				row('seg-1', 'One'),
				row('seg-1', 'Two, mine', 'kept'),
				row('seg-2', 'Three'),
				row('seg-3', 'Four')
			]
		);
		const takeOut = (key: string) => {
			opened.hydrated.variants = withoutPost(opened.hydrated.variants, opened.posts, key);
			opened.posts = opened.posts.filter((post) => post.key !== key);
			return saved(opened).map(([, body]) => body);
		};
		expect(takeOut('seg-2')).toEqual(['One', 'Two, mine', 'Four']);
		expect(takeOut('seg-3')).toEqual(['One', 'Two, mine']);
	});

	it('comes back from the image editor', () => {
		const kept: VariantPost['kept'] = [
			{
				id: 'row-2',
				body: 'Two, mine',
				title: '',
				description: '',
				url: '',
				settings: { mentions: { version: 1, spans: [] } },
				media: [{ media_id: 'photo-1', role: 'attachment' }]
			}
		];
		const payload = parseComposerHandoffPayload(
			JSON.parse(
				JSON.stringify({
					posts: [{ key: 'seg-1', content: 'One', mediaIds: [] }],
					variants: [
						['x-1', { 'seg-1': { content: 'One', mediaIds: [], contentInherited: true, kept } }]
					],
					active_post_index: 0,
					selected_account_ids: ['x-1'],
					selected_social_set_id: '',
					active_variant_account_id: 'x-1',
					publication_id: 'pub-1',
					link_url: '',
					selected_time: null,
					random_delay_override: 'default',
					revision: 2,
					settings_by_account: {},
					segment_settings_by_post: {},
					media_settings_by_account: {}
				})
			)
		);
		expect(payload?.variants?.[0][1]['seg-1'].kept).toEqual(kept);
	});
});
