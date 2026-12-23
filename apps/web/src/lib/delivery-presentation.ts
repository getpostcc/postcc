import type { components } from '#lib/api/types.js';
import { m } from '#lib/paraglide/messages.js';

export type {
	DeliveryOutcomeBucket,
	DeliveryOutcomeCounts,
	DeliveryOutcomeInput
} from './delivery-outcome';
export { deliveryOutcomeBucket, deliveryOutcomeSummary } from './delivery-outcome';

export type DeliveryRecoveryAction =
	components['schemas']['ProviderDeliveryResponse']['recovery_action'];

export type DeliveryPresentation = {
	state?: string;
	recovery_action?: DeliveryRecoveryAction;
};

export function deliveryStateLabel(state: string) {
	if (state === 'queued') return m.common_queued();
	if (state === 'submitted') return m.publication_delivery_submitted();
	if (state === 'awaiting_user') return m.publication_delivery_awaiting_user();
	if (state === 'processing') return m.publication_delivery_processing();
	if (state === 'provider_scheduled') return m.publication_delivery_provider_scheduled();
	if (state === 'live') return m.publication_delivery_live();
	if (state === 'rejected') return m.publication_delivery_rejected();
	if (state === 'ambiguous') return m.publication_delivery_ambiguous();
	if (state === 'manual_resolution') return m.publication_delivery_manual_resolution();
	if (state === 'published' || state === 'success') return m.activity_status_published();
	if (state === 'publishing') return m.activity_status_publishing();
	if (state === 'failed') return m.activity_status_failed();
	if (state === 'scheduled') return m.activity_status_scheduled();
	if (state === 'draft') return m.activity_status_draft();
	if (state === 'skipped') return m.activity_destination_skipped();
	return state || m.common_pending();
}

export function deliveryRecoveryAction(
	delivery: DeliveryPresentation | undefined,
	renditionStatus: string,
	errorAction = ''
): DeliveryRecoveryAction {
	// Without a delivery nothing was sent, so what stopped it can be tried again.
	// The server applies the same rule (lifecycle.failedBeforeSending).
	if (!delivery && renditionStatus === 'failed') {
		return errorAction === 'reconnect' || errorAction === 'retry' ? 'retry' : 'none';
	}
	if (delivery?.recovery_action === 'retry') {
		return renditionStatus === 'failed' ? 'retry' : 'none';
	}
	if (delivery?.recovery_action === 'reconcile') return 'reconcile';
	if (delivery?.recovery_action === 'manual_resolution') return 'manual_resolution';
	return 'none';
}

/** What went wrong in a send that a later one has replaced, for the history. */
export function pastFailureReason(kind = '') {
	switch (kind) {
		case 'auth_expired':
		case 'reconnect_required':
			return m.publication_history_failure_authorization();
		case 'permission':
			return m.publication_history_failure_permission();
		case 'validation':
		case 'duplicate_content':
			return m.publication_history_failure_content();
		case 'rate_limited':
			return m.publication_history_failure_rate_limited();
		case 'network':
		case 'provider_server':
			return m.publication_history_failure_unreachable();
		default:
			return m.activity_unknown_failure();
	}
}

export function deliveryStatusClass(state: string) {
	if (state === 'live' || state === 'published' || state === 'success') {
		return 'text-success-foreground';
	}
	if (state === 'rejected' || state === 'failed' || state === 'manual_resolution') {
		return 'text-destructive';
	}
	if (
		state === 'queued' ||
		state === 'submitted' ||
		state === 'processing' ||
		state === 'awaiting_user'
	) {
		return 'text-info-foreground';
	}
	return 'text-muted-foreground';
}
