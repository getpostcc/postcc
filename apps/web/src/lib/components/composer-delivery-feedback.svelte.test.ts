import { expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';
import ComposerDeliveryFeedback from './composer-delivery-feedback.svelte';

const actions = { onRetry: vi.fn(), onManualResolution: vi.fn(), onCreateAnother: vi.fn() };
const sent = (id: string, state: string) => ({
	id,
	social_account_id: `account-${id}`,
	platform: 'tiktok',
	target_key: 'tiktok',
	status: 'publishing',
	external_url: '',
	delivery: {
		current_attempt_created_at: '2026-12-28T12:00:00Z',
		current_attempt_id: `attempt-${id}`,
		current_attempt_number: 1,
		recovery_action: 'reconcile' as const,
		state,
		target_key: 'tiktok'
	}
});

it('says the last step is in TikTok once the video is in the inbox', async () => {
	const screen = render(ComposerDeliveryFeedback, {
		publicationID: 'post-1',
		renditions: [sent('one', 'awaiting_user')],
		...actions
	});
	await expect
		.element(page.getByRole('status').first())
		.toHaveTextContent('Finish publishing in TikTok');
	await screen.rerender({
		renditions: [sent('one', 'awaiting_user'), sent('two', 'awaiting_user')]
	});
	await expect
		.element(page.getByRole('status').first())
		.toHaveTextContent('Finish publishing in TikTok');
});

it('still says when nobody knows whether the post went out', async () => {
	render(ComposerDeliveryFeedback, {
		publicationID: 'post-1',
		renditions: [sent('one', 'ambiguous')],
		...actions
	});
	await expect
		.element(page.getByRole('status').first())
		.toHaveTextContent('It is not certain yet whether it went out.');
});
