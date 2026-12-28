import { z } from 'zod';
import type { components } from '#lib/api/types.js';
import type { HandoffJSONValue } from '#lib/editor-handoff.ts';
import type { ComposerPublicationPayload } from './modes';

type Rendition = Pick<components['schemas']['RenditionResponse'], 'segments'>;
type Row = NonNullable<Rendition['segments']>[number];
type RowInput = ComposerPublicationPayload['renditions'][number]['segments'][number];

/**
 * Text an account has besides the shared parts, mostly for a part that is gone
 * from the shared post. The account still sends it, right above the part it is
 * stored with, or below the last one.
 */
export interface KeptPart {
	id: string;
	below?: boolean;
	/** The account put it there itself. It is not left from a part that is gone. */
	added?: boolean;
	body: string;
	title: string;
	description: string;
	url: string;
	settings: RowInput['settings'];
	media: RowInput['media'];
}

const keptPartsSchema: z.ZodType<KeptPart[]> = z.array(
	z.object({
		id: z.string(),
		below: z.boolean().optional(),
		added: z.boolean().optional(),
		body: z.string(),
		title: z.string(),
		description: z.string(),
		url: z.string(),
		settings: z.record(z.string(), z.unknown()),
		media: z.array(
			z.object({
				media_id: z.string(),
				role: z.string(),
				alt_text: z.string().optional(),
				thumbnail_timestamp_ms: z.number().optional(),
				settings: z.record(z.string(), z.unknown()).optional()
			})
		)
	})
);

export function readKeptParts(value: HandoffJSONValue | undefined): KeptPart[] | undefined {
	const parsed = keptPartsSchema.safeParse(value);
	return parsed.success && parsed.data.length > 0 ? parsed.data : undefined;
}

export interface AccountRows {
	/** The row of each shared part. */
	parts: Map<string, Row>;
	comments: Set<Row>;
	/** By the part it is stored with. */
	kept: Map<string, KeptPart[]>;
}

/**
 * Tells what an account's rows are. Text kept of a part that is gone carries a
 * mark and never stands for a part. Of the others the first row of a part stands
 * for it. A further one is the first comment below everything else, or else text
 * the account added. The server reads the rows by the same rule: `StandForPart`
 * in publicationsource/rows.go.
 */
export function readAccountRows(rendition: Rendition): AccountRows {
	const rows = [...(rendition.segments ?? [])].sort(
		(left, right) => left.position - right.position
	);
	const parts = new Map<string, Row>();
	for (const row of rows) {
		if (!row.part_removed && !parts.has(row.publication_segment_id)) {
			parts.set(row.publication_segment_id, row);
		}
	}
	const isPart = (row: Row) => parts.get(row.publication_segment_id) === row;
	const lastPart = rows.findLast(isPart);
	const end = rows.findLastIndex((row) => row.part_removed || isPart(row));
	const comments = new Set<Row>();
	const kept = new Map<string, KeptPart[]>();
	for (const [index, row] of rows.entries()) {
		if (isPart(row)) continue;
		// A first comment is one text without media.
		if (
			index > end &&
			!row.media?.length &&
			!rows
				.slice(index + 1)
				.some((other) => other.publication_segment_id === row.publication_segment_id)
		) {
			comments.add(row);
			continue;
		}
		const next = rows.slice(index + 1).find(isPart);
		const place = (next ?? lastPart ?? row).publication_segment_id;
		kept.set(place, [...(kept.get(place) ?? []), keptPart(row, !next)]);
	}
	return { parts, comments, kept };
}

function keptPart(row: Row, below: boolean): KeptPart {
	const part: KeptPart = {
		id: row.id,
		body: row.body_override ?? row.body,
		title: row.title,
		description: row.description,
		url: row.url ?? '',
		settings: row.settings ?? {},
		media: (row.media ?? []).map(keptMedia)
	};
	if (below) part.below = true;
	if (!row.part_removed) part.added = true;
	return part;
}

function keptMedia(item: NonNullable<Row['media']>[number]): KeptPart['media'][number] {
	const media: KeptPart['media'][number] = { media_id: item.id, role: item.role || 'attachment' };
	if (item.alt_text) media.alt_text = item.alt_text;
	if (item.thumbnail_timestamp_ms) media.thumbnail_timestamp_ms = item.thumbnail_timestamp_ms;
	if (item.settings && Object.keys(item.settings).length > 0) media.settings = item.settings;
	return media;
}

/** Puts what goes out above and below a part around it. */
export function aroundPart<T>(
	kept: readonly KeptPart[] | undefined,
	part: T,
	entry: (part: KeptPart) => T
): T[] {
	const entries = (below: boolean) =>
		(kept ?? []).filter((item) => Boolean(item.below) === below).map(entry);
	return [...entries(false), part, ...entries(true)];
}
