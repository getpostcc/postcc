import { z } from 'zod';
import { m } from '#lib/paraglide/messages.js';
import { getLocaleTag } from '#lib/i18n.ts';
import { formatBytes } from '#lib/byte-size.ts';
import { serverText } from '#lib/server-text.svelte.ts';
import type { components } from '#lib/api/types.js';

export type ValidationIssue = components['schemas']['ValidationIssue'];

export interface ComposerIssue {
	id: string;
	message: string;
	severity: 'error' | 'warning';
	code?: string;
	accountId?: string;
	targetLabel?: string;
	recoveryHref?: string;
	provider?: string;
	field?: string;
	segmentId?: string;
	scopeId?: string;
	mediaId?: string;
}

export interface ComposerIssueDestination {
	accountId: string;
	provider: string;
	label: string;
}

export interface TargetedComposerIssue {
	id: string;
	message: string;
	severity?: 'error' | 'warning';
	code?: string;
	accountId: string;
	targetLabel: string;
	recoveryHref?: string;
	provider?: string;
	field?: string;
	segmentId?: string;
	scopeId?: string;
	mediaId?: string;
}

const sharedComposerIssueCodes = new Set(['media_required']);

const textLimitIssueCodes = new Set(['text_too_long', 'dynamic_text_limit']);

export function isTextLimitIssue(issue: Pick<ComposerIssue, 'code'>): boolean {
	return Boolean(issue.code && textLimitIssueCodes.has(issue.code));
}

export function isSharedComposerIssue(issue: ValidationIssue): boolean {
	return sharedComposerIssueCodes.has(issue.code);
}

export function isAccountSpecificIssue(issue: ValidationIssue): boolean {
	if (isSharedComposerIssue(issue)) return false;
	return Boolean(issue.provider?.trim() || issue.profile?.trim() || issue.output_profile?.trim());
}

export function issueMatchesProvider(issue: ValidationIssue, provider: string): boolean {
	return issue.provider?.trim().toLowerCase() === provider.trim().toLowerCase();
}

export function uniqueIssueMessages(messages: Array<string | null | undefined>): string[] {
	const normalized = messages
		.map((message) => message?.trim())
		.filter((message): message is string => Boolean(message));
	return Array.from(new Set(normalized));
}

const imageSizeParameters = z.object({
	size_bytes: z.number().finite().nonnegative(),
	max_size_bytes: z.number().finite().positive()
});

// The server writes validation messages in English. The ones nearly every first
// post meets are translated here by their stable code; the rest come from the
// server text catalogue of the reader's language.
const requiredFieldMessages = new Map([
	['title_required', m.compose_issue_title_required],
	['description_required', m.compose_issue_description_required],
	['accounts_required', m.compose_choose_account_blocker]
]);
const requiredMediaMessages = new Map([
	['Add a video.', m.compose_issue_add_video],
	['Add an image.', m.compose_issue_add_image],
	['Add an image or video.', m.compose_issue_add_image_or_video]
]);

function issueMessage(issue: Pick<ValidationIssue, 'code' | 'message' | 'parameters'>): string {
	const required =
		issue.code === 'media_required'
			? requiredMediaMessages.get(issue.message)
			: requiredFieldMessages.get(issue.code);
	if (required) return required();
	if (issue.code !== 'media_size') return serverText(issue.message);
	const parameters = imageSizeParameters.safeParse(issue.parameters);
	if (!parameters.success) return serverText(issue.message);
	const options = {
		base: 'si',
		locale: getLocaleTag(),
		maximumFractionDigits: 2
	} satisfies Parameters<typeof formatBytes>[1];
	const size = formatBytes(parameters.data.size_bytes, options);
	const limit = formatBytes(parameters.data.max_size_bytes, options);
	return size && limit ? m.compose_image_size_limit({ size, limit }) : issue.message;
}

// Apply this where server issues enter the composer, so every list shows the same wording.
export function localizedIssues(issues: ValidationIssue[]): ValidationIssue[] {
	return issues.map((issue) => ({ ...issue, message: issueMessage(issue) }));
}

type ResolvedAccountCapability = components['schemas']['ResolvedAccountCapability'];

/**
 * The issues of one resolved account, in the reader's language.
 *
 * A provider can answer that the account cannot post right now: TikTok does
 * when a creator reaches its posting cap, and its guidelines require stopping
 * the attempt and asking to try again later. The server reports that as the
 * capability's own reason, not as an issue. It is listed here as an error so
 * the publish button stops with that reason wherever problems are shown.
 */
export function capabilityIssues(
	capability: Pick<
		ResolvedAccountCapability,
		'issues' | 'unavailable_reason' | 'provider' | 'profile' | 'output_profile'
	>
): ValidationIssue[] {
	const issues = localizedIssues(capability.issues ?? []);
	const reason = capability.unavailable_reason?.trim();
	if (!reason) return issues;
	const message = serverText(reason);
	if (issues.some((issue) => issue.severity === 'error' && issue.message === message)) {
		return issues;
	}
	return [
		...issues,
		{
			severity: 'error',
			code: 'account_unavailable',
			message,
			fallback_message: reason,
			provider: capability.provider,
			profile: capability.profile,
			output_profile: capability.output_profile
		}
	];
}

export function composerIssues(
	localErrors: string[],
	validationIssues: ValidationIssue[],
	destinations: ComposerIssueDestination[] = [],
	targetedIssues: TargetedComposerIssue[] = []
): ComposerIssue[] {
	const issues: ComposerIssue[] = localErrors.map((message, index) => ({
		id: `local-${index}-${message}`,
		message,
		severity: 'error'
	}));
	for (const issue of targetedIssues) {
		issues.push({
			...issue,
			// The same server issue also arrives as a validation issue; both must read alike to merge.
			message: issue.code
				? issueMessage({ code: issue.code, message: issue.message })
				: issue.message,
			severity: issue.severity ?? 'error'
		});
	}
	for (const issue of validationIssues) {
		if (issue.severity === 'info') continue;
		const matchingDestinations = isAccountSpecificIssue(issue)
			? destinations.filter((destination) => issueMatchesProvider(issue, destination.provider))
			: [];
		const targets = isAccountSpecificIssue(issue)
			? matchingDestinations.length > 0
				? matchingDestinations
				: [
						{
							accountId: '',
							provider: issue.provider ?? '',
							label: issue.provider ?? ''
						}
					]
			: [{ accountId: '', provider: '', label: '' }];
		for (const target of targets) {
			issues.push({
				id: `${issue.code}-${target.accountId}-${issue.segment_id ?? ''}-${issue.scope_id ?? ''}-${issue.field ?? ''}-${issue.media_id ?? ''}-${issue.message}`,
				message: issueMessage(issue),
				severity: issue.severity === 'warning' ? 'warning' : 'error',
				code: issue.code,
				accountId: target.accountId || undefined,
				targetLabel: target.label || undefined,
				provider: issue.provider || undefined,
				field: issue.field || undefined,
				segmentId: issue.segment_id || undefined,
				scopeId: issue.scope_id || undefined,
				mediaId: issue.media_id || undefined
			});
		}
	}
	// A requirement every destination shares is listed once, without an account.
	const shared = new Set(
		issues
			.filter((issue) => !issue.accountId && issue.code && sharedComposerIssueCodes.has(issue.code))
			.map((issue) => `${issue.code}:${issue.message}`)
	);
	const listed = issues.filter(
		(issue) => !issue.accountId || !shared.has(`${issue.code}:${issue.message}`)
	);
	return listed.filter(
		(issue, index) =>
			listed.findIndex(
				(candidate) =>
					candidate.message === issue.message &&
					candidate.severity === issue.severity &&
					candidate.accountId === issue.accountId &&
					candidate.segmentId === issue.segmentId &&
					candidate.scopeId === issue.scopeId &&
					candidate.field === issue.field &&
					candidate.mediaId === issue.mediaId
			) === index
	);
}
