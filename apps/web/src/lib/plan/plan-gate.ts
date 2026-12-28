// Sending needs a plan. The server answers a post, a schedule or a reply with
// 402 plan_required when none is running; the plan dialog opens, and the very
// same request goes out again once the plan has started, so nobody presses
// Publish twice. It sits in the API client, so it covers every page that sends
// something. A request that schedules or publishes a post carries an
// Idempotency-Key from the start: however often it is sent, it counts once.
//
// Doing this in the API client follows another version of OpenPost, named in
// NOTICE.md.
import type { Middleware } from 'openapi-fetch';
import type { components } from '#lib/api/types.js';
import {
	captureQueryMutationSession,
	queryMutationSessionIsCurrent,
	type QueryMutationSession
} from '#lib/query/authorization-boundary.ts';
import type { WaitingSend } from './plan-dialog-state.svelte.ts';

const PLAN_REQUIRED = 'plan_required';
const KEY = 'Idempotency-Key';
const TAKES_KEY = /^\/publications\/\{id\}\/(publish-now|schedule)$/;
const PUBLISHES = /^\/publications\/\{id\}\/(publish-now|schedule|retry-failed|renditions\/)/;

export function isPlanRequired(error: unknown): boolean {
	return (
		typeof error === 'object' && error !== null && 'code' in error && error.code === PLAN_REQUIRED
	);
}

async function asksForPlan(response: Response): Promise<boolean> {
	if (response.status !== 402) return false;
	const problem: components['schemas']['ErrorModel'] | null = await response
		.clone()
		.json()
		.catch(() => null);
	return isPlanRequired(problem);
}

async function waitingSend(
	path: string,
	publicationId: string | undefined,
	request: Request
): Promise<WaitingSend> {
	if (path.startsWith('/publications/batch-schedule/')) return { kind: 'schedule' };
	if (!PUBLISHES.test(path)) return { kind: 'reply' };
	const kind = path.endsWith('/schedule') ? 'schedule' : 'now';
	const key = request.headers.get(KEY);
	if (!key || !TAKES_KEY.test(path)) return { publicationId, kind };
	const body: { expected_revision: number } = await request.clone().json();
	return { publicationId, kind, again: { key, revision: body.expected_revision } };
}

/** Add it last: it then sees an answer first, and what comes back is what every page gets. */
export function planChoice(): Middleware {
	const sent = new Map<string, { request: Request; session: QueryMutationSession }>();
	return {
		onRequest({ id, request, schemaPath }) {
			// An upload sends nothing to a platform, and its body is too large to keep.
			const form = request.headers.get('Content-Type')?.startsWith('multipart/');
			if (request.method !== 'POST' || form) return;
			if (TAKES_KEY.test(schemaPath) && !request.headers.has(KEY)) {
				request.headers.set(KEY, crypto.randomUUID());
			}
			// Paying takes a while. What one person sent never goes out for the next one signed in.
			sent.set(id, { request: request.clone(), session: captureQueryMutationSession() });
		},
		async onResponse({ id, response, schemaPath, params, options }) {
			const first = sent.get(id);
			sent.delete(id);
			if (!first) return;
			let answer = response;
			while ((await asksForPlan(answer)) && queryMutationSessionIsCurrent(first.session)) {
				const publicationId = params.path?.id;
				// Signing in uses this client too, and never needs the dialog.
				const { planDialog } = await import('./plan-dialog-state.svelte.ts');
				const started = await planDialog.ask(
					await waitingSend(
						schemaPath,
						publicationId ? String(publicationId) : undefined,
						first.request
					)
				);
				if (!started || !queryMutationSessionIsCurrent(first.session)) break;
				answer = await options.fetch(first.request.clone());
			}
			return answer;
		},
		onError({ id }) {
			sent.delete(id);
		}
	};
}
