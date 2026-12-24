export type DeliveryOutcomeBucket = 'succeeded' | 'pending' | 'failed' | 'manual';

export type DeliveryOutcomeInput = {
	status: string;
	error_retryable?: boolean;
	delivery?: {
		state?: string | null;
		recovery_action?: string | null;
	} | null;
};

export type DeliveryOutcomeCounts = Record<DeliveryOutcomeBucket, number>;

/**
 * The state to show for a destination. The delivery knows it best, except after a
 * retry was accepted: until that attempt starts, the delivery still describes the
 * refused one before it.
 */
export function deliveryState(rendition: DeliveryOutcomeInput): string {
	const state = rendition.delivery?.state;
	const sendingAgain = rendition.status === 'scheduled' || rendition.status === 'publishing';
	if (state === 'rejected' && sendingAgain) return rendition.status;
	return state || rendition.status;
}

/** The platform's answer was lost, and PostCC repeats the send without a person. */
export function deliveryIsSendingAgain(rendition: DeliveryOutcomeInput): boolean {
	return deliveryState(rendition) === 'ambiguous' && rendition.error_retryable === true;
}

export function deliveryOutcomeBucket(rendition: DeliveryOutcomeInput): DeliveryOutcomeBucket {
	const state = deliveryState(rendition);
	if (state === 'live' || state === 'published' || state === 'success') return 'succeeded';
	// The platform is still at work and PostCC asks it for the result by itself,
	// so there is nothing for a person to check yet.
	if (state === 'processing') return 'pending';
	if (deliveryIsSendingAgain(rendition)) return 'pending';
	if (
		state === 'ambiguous' ||
		state === 'manual_resolution' ||
		rendition.delivery?.recovery_action === 'reconcile' ||
		rendition.delivery?.recovery_action === 'manual_resolution'
	) {
		return 'manual';
	}
	if (state === 'rejected' || state === 'failed') return 'failed';
	return 'pending';
}

export function deliveryOutcomeSummary(renditions: DeliveryOutcomeInput[]) {
	const counts = {
		succeeded: 0,
		pending: 0,
		failed: 0,
		manual: 0
	} satisfies DeliveryOutcomeCounts;
	for (const rendition of renditions) counts[deliveryOutcomeBucket(rendition)] += 1;
	return counts;
}

/** Published, but the platform's address of the post is not stored yet: it can follow a moment later. */
export function deliveryAwaitsLink(
	renditions: Array<
		DeliveryOutcomeInput & {
			external_url?: string | null;
			delivery?: { external_url?: string | null } | null;
		}
	>
): boolean {
	return renditions.some(
		(rendition) =>
			deliveryOutcomeBucket(rendition) === 'succeeded' &&
			!rendition.external_url &&
			!rendition.delivery?.external_url
	);
}

/** Whether every account's result is known, so nothing is left to wait for. */
export function deliveryIsSettled(renditions: DeliveryOutcomeInput[]): boolean {
	return renditions.every((rendition) => deliveryOutcomeBucket(rendition) !== 'pending');
}
