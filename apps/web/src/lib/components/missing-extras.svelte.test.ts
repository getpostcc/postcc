import { expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';
import PublicationDeliveryCard from './publication-delivery-card.svelte';

const published = {
	id: 'rendition-1',
	platform: 'youtube',
	target_key: 'youtube',
	status: 'published',
	external_url: 'https://www.youtube.com/watch?v=video-1'
};

it('says what a published video is missing, why, and adds it with one press', async () => {
	const onRetry = vi.fn();
	render(PublicationDeliveryCard, {
		rendition: {
			...published,
			missing_extras: [
				{ extra: 'thumbnail', reason: 'verify_phone', adding: false },
				{ extra: 'playlist', reason: 'not_found', adding: false }
			]
		},
		onRetry
	});
	const notice = page.getByTestId('missing-extras');
	await expect.element(notice).toHaveTextContent(/It is published, so do not post it again/);
	await expect.element(notice).toHaveTextContent(/Cover image.*verified phone number/);
	await expect.element(notice).toHaveTextContent(/Playlist.*YouTube cannot find/);
	await expect
		.element(page.getByRole('link', { name: 'Verify phone number' }))
		.toHaveAttribute('href', 'https://www.youtube.com/verify');
	await expect.element(page.getByText('Published', { exact: true })).toBeVisible();
	await page.getByRole('button', { name: 'Add what is missing' }).click();
	expect(onRetry).toHaveBeenCalledExactlyOnceWith('rendition-1');
});

it('leaves the reader alone while PostCC adds it', async () => {
	render(PublicationDeliveryCard, {
		rendition: {
			...published,
			missing_extras: [{ extra: 'thumbnail', reason: 'busy', adding: true }]
		},
		onRetry: vi.fn()
	});
	await expect
		.element(page.getByTestId('missing-extras'))
		.toHaveTextContent(/PostCC is adding this by itself/);
	expect(page.getByRole('button').elements()).toHaveLength(0);
});

it('sends to the account first when only reconnecting helps', async () => {
	const onManualResolution = vi.fn();
	render(PublicationDeliveryCard, {
		rendition: {
			...published,
			missing_extras: [{ extra: 'caption', reason: 'reconnect', adding: false }]
		},
		onRetry: vi.fn(),
		onManualResolution
	});
	await page.getByRole('button', { name: 'Reconnect account' }).click();
	expect(onManualResolution).toHaveBeenCalledExactlyOnceWith('rendition-1');
});

it('shows a reader who cannot edit what is missing without a button', async () => {
	render(PublicationDeliveryCard, {
		rendition: {
			...published,
			missing_extras: [{ extra: 'caption', reason: 'refused', adding: false }]
		}
	});
	await expect.element(page.getByTestId('missing-extras')).toHaveTextContent(/Caption file/);
	expect(page.getByRole('button').elements()).toHaveLength(0);
});

it('keeps the whole width on a phone, beside the link to the platform', async () => {
	await page.viewport(390, 844);
	render(PublicationDeliveryCard, {
		rendition: {
			...published,
			missing_extras: [{ extra: 'thumbnail', reason: 'verify_phone', adding: false }]
		},
		destinationLabel: 'The last ferry, the official channel',
		onRetry: vi.fn()
	});
	const notice = page.getByTestId('missing-extras');
	await expect.element(notice).toBeVisible();
	expect(notice.element().getBoundingClientRect().width).toBeGreaterThan(250);
	expect(document.documentElement.scrollWidth).toBeLessThanOrEqual(390);
});
