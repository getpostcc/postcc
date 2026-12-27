import { afterEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';
import LatePost from './late-post.svelte';
import PublicationDeliveryCard from './publication-delivery-card.svelte';

const waiting = {
	id: 'rendition-1',
	platform: 'x',
	target_key: 'x',
	status: 'scheduled',
	external_url: '',
	reconnect_wait_until: '2027-01-12T12:00:00Z'
};

afterEach(() => vi.useRealTimers());

it('says that a planned post waits, until when, and where to reconnect', async () => {
	vi.useFakeTimers({ toFake: ['Date'], now: new Date('2027-01-06T11:00:00Z') });
	const onManualResolution = vi.fn();
	render(PublicationDeliveryCard, { rendition: waiting, onManualResolution });
	await expect.element(page.getByText('Waiting for the account', { exact: true })).toBeVisible();
	await expect
		.element(page.getByTestId('reconnect-wait'))
		.toHaveTextContent(/within 24 hours.*goes out by itself.*kept until Jan 12, 2027/);
	await page.getByRole('button', { name: 'Reconnect account' }).click();
	expect(onManualResolution).toHaveBeenCalledExactlyOnceWith('rendition-1');
});

it('only explains to people who cannot reconnect the account', async () => {
	vi.useFakeTimers({ toFake: ['Date'], now: new Date('2027-01-06T13:00:00Z') });
	render(PublicationDeliveryCard, { rendition: waiting });
	await expect
		.element(page.getByTestId('reconnect-wait'))
		.toHaveTextContent(/already more than 24 hours late, so you are asked before it goes out/);
	await expect.element(page.getByRole('button')).not.toBeInTheDocument();
});

it('asks whether a late post should still go out', async () => {
	const onSend = vi.fn();
	const onCancel = vi.fn();
	const question = {
		accounts: 'Harbour',
		planned: '2027-01-04T12:00:00Z',
		until: '2027-01-14T12:00:00Z',
		canMove: true
	};
	const { rerender } = await render(LatePost, { ...question, onSend, onCancel });
	const notice = page.getByTestId('late-post');
	await expect
		.element(notice)
		.toHaveTextContent(
			/Still send this post\?.*Harbour.*Jan 4, 2027.*Jan 14, 2027.*new time below/
		);
	await page.getByRole('button', { name: 'Send now' }).click();
	expect(onSend).toHaveBeenCalledOnce();
	await page.getByRole('button', { name: "Don't send" }).click();
	expect(onCancel).toHaveBeenCalledOnce();

	await rerender({ ...question, canMove: false, onSend: undefined, onCancel: undefined });
	await expect.element(page.getByRole('button')).not.toBeInTheDocument();
	await expect.element(notice).not.toHaveTextContent('new time below');
});

it('marks a destination nobody has decided about', async () => {
	render(PublicationDeliveryCard, {
		rendition: {
			...waiting,
			reconnect_wait_until: undefined,
			late_answer_until: '2027-01-14T12:00:00Z'
		}
	});
	await expect.element(page.getByText('Waiting for your decision', { exact: true })).toBeVisible();
});
