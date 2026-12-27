import type { components } from '#lib/api/types.js';
import { m } from '#lib/paraglide/messages.js';
import { formatWaitUntil } from '#lib/reconnect-wait.ts';
import { serverText } from '#lib/server-text.svelte.ts';

type Notification = components['schemas']['UserNotification'];
type NotificationAction = components['schemas']['NotificationAction'];

const ownershipKind = 'organization_ownership_nomination';
const missingExtrasKind = 'post_missing_extras';
const reconnectWaitKind = 'reconnect_wait';
const latePostsKind = 'late_posts';
const ownershipReviewAction = 'ownership_transfer.review';

interface NotificationPresentation {
	title: string;
	body: string;
	actions: NotificationAction[];
}

interface SemanticNotificationPayload {
	kind?: string;
	organization_name?: string;
	destination?: string;
	account_label?: string;
	wait_stage?: string;
	wait_until?: string;
	several?: boolean;
}

interface SemanticPayloadRecord {
	kind?: unknown;
	organization_name?: unknown;
	destination?: unknown;
	account_label?: unknown;
	wait_stage?: unknown;
	wait_until?: unknown;
	several?: unknown;
}

export function presentNotification(notification: Notification): NotificationPresentation {
	// The server writes notifications in English; the catalogue of the reader's language has
	// the titles, bodies and action labels it knows.
	const actions = (notification.actions ?? []).map((action) => ({
		...action,
		label: serverText(action.label)
	}));
	const stored = {
		title: serverText(notification.title),
		body: serverText(notification.body),
		actions
	};
	const payload = parseSemanticPayload(notification.payload_json);
	if (payload.kind === missingExtrasKind && payload.destination) {
		return {
			title: m.notifications_missing_extras_title(),
			body: m.notifications_missing_extras_body({ destination: payload.destination }),
			actions: actions.map((action) => ({ ...action, label: m.common_open_post() }))
		};
	}
	if (payload.kind === reconnectWaitKind && payload.account_label && payload.wait_until) {
		return {
			title: reconnectWaitTitle(payload.wait_stage, payload.account_label),
			body: m.notifications_wait_body({ date: formatWaitUntil(payload.wait_until) }),
			actions: actions.map((action) => ({ ...action, label: m.common_reconnect_account() }))
		};
	}
	if (payload.kind === latePostsKind && payload.account_label) {
		const account = payload.account_label;
		return {
			title: payload.several
				? m.notifications_late_many_title({ account })
				: m.notifications_late_one_title({ account }),
			body: payload.several ? m.notifications_late_many_body() : m.notifications_late_one_body(),
			actions: actions.map((action) => ({ ...action, label: m.late_post_decide() }))
		};
	}
	if (notification.type !== 'ownership_transfer') return stored;
	if (payload.kind !== ownershipKind || !payload.organization_name) return stored;
	return {
		title: m.notifications_ownership_transfer_title(),
		body: m.notifications_ownership_transfer_body({ organization: payload.organization_name }),
		actions: actions.map((action) =>
			action.label === ownershipReviewAction
				? { ...action, label: m.notifications_ownership_transfer_review() }
				: action
		)
	};
}

function reconnectWaitTitle(stage: string | undefined, account: string): string {
	switch (stage) {
		case 'still':
			return m.notifications_wait_still_title({ account });
		case 'last_day':
			return m.notifications_wait_last_title({ account });
		default:
			return m.notifications_wait_started_title({ account });
	}
}

function parseOptionalPayloadString(value: unknown): string | undefined {
	return typeof value === 'string' ? value : undefined;
}

function parseSemanticPayload(raw: string): SemanticNotificationPayload {
	try {
		const parsed: unknown = JSON.parse(raw);
		if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
		// SAFETY: The guard above proves JSON.parse returned a non-array object; the local
		// SemanticPayloadRecord keeps only the optional fields this parser accepts.
		const payload = parsed as SemanticPayloadRecord;
		return {
			kind: parseOptionalPayloadString(payload.kind),
			organization_name: parseOptionalPayloadString(payload.organization_name),
			destination: parseOptionalPayloadString(payload.destination),
			account_label: parseOptionalPayloadString(payload.account_label),
			wait_stage: parseOptionalPayloadString(payload.wait_stage),
			wait_until: parseOptionalPayloadString(payload.wait_until),
			several: payload.several === true
		};
	} catch {
		return {};
	}
}

export function isSafeLocalNotificationHref(href: string | undefined): href is string {
	return Boolean(href?.startsWith('/') && !href.startsWith('//') && !href.includes('\\'));
}
