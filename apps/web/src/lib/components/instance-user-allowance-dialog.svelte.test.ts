import { afterEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import InstanceUserAllowanceDialog from './instance-user-allowance-dialog.svelte';
import '../../routes/layout.css';

type Grant = components['schemas']['AllowanceGrantResponse'];
type InstanceUser = components['schemas']['InstanceUserResponse'];

afterEach(() => {
	vi.restoreAllMocks();
});

const createdAt = '2026-12-01T00:00:00Z';
const user: InstanceUser = {
	id: 'user-7',
	email: 'mira@example.com',
	display_name: 'Mira',
	avatar_url: '',
	is_admin: false,
	created_at: createdAt,
	last_active_at: createdAt,
	organization_count: 1,
	workspace_count: 1,
	social_account_count: 0,
	publication_count: 0,
	plan_ids: []
};

const reward = (limit_key: string, amount: number, expires_at?: string): Grant => {
	const grant: Grant = {
		limit_key,
		amount,
		source: 'task',
		source_key: 'first_draft',
		created_at: createdAt
	};
	if (expires_at) grant.expires_at = expires_at;
	return grant;
};

function setup(grants: Grant[], status = 200) {
	const get = vi.spyOn(client, 'GET').mockResolvedValue(
		status === 200
			? { data: { organization_id: 'org-7', grants }, response: new Response() }
			: {
					error: { status, detail: 'user has no personal organization' },
					response: new Response(null, { status })
				}
	);
	const put = vi.spyOn(client, 'PUT').mockResolvedValue({
		data: { organization_id: 'org-7', limit_key: '', amount: 0 },
		response: new Response()
	});
	render(InstanceUserAllowanceDialog, { open: true, user, onOpenChange: vi.fn() });
	return { get, put };
}

const amount = (label: string) => page.getByRole('spinbutton', { name: label, exact: true });
const save = () => page.getByRole('button', { name: 'Save', exact: true });

it('shows what is on record and saves only the limits that changed, storage in bytes', async () => {
	const { get, put } = setup([
		reward('publications_monthly', 5),
		// A trial that ran out no longer adds anything.
		reward('social_accounts', 14, '2026-01-01T00:00:00Z'),
		{
			limit_key: 'social_accounts',
			amount: 2,
			source: 'admin',
			source_key: 'adjustment',
			note: 'early tester',
			created_at: createdAt
		}
	]);
	await expect
		.element(page.getByRole('heading', { name: 'Adjust allowance for Mira' }))
		.toBeVisible();
	expect(get).toHaveBeenCalledWith(
		'/admin/users/{user_id}/allowance-grants',
		expect.objectContaining({ params: { path: { user_id: 'user-7' } } })
	);
	await expect.element(amount('Accounts')).toHaveValue(2);
	await expect.element(amount('Posts a month')).toHaveValue(0);
	await expect.element(page.getByText('Starter tasks: +5')).toBeVisible();
	await expect.element(page.getByText('Starter tasks: +14')).not.toBeInTheDocument();
	await expect.element(page.getByText('Reason: early tester')).toBeVisible();
	await expect.element(save()).toBeDisabled();

	await amount('Posts a month').fill('20');
	await amount('Media storage (GB)').fill('2.5');
	await amount('Accounts').fill('0');
	await page.getByLabelText('Reason (optional)').fill('  launch partner ');
	await save().click();

	await expect.element(page.getByText('Allowance saved')).toBeVisible();
	const path = '/admin/users/{user_id}/allowance-grants/{limit_key}';
	expect(put).toHaveBeenCalledTimes(3);
	expect(put).toHaveBeenNthCalledWith(1, path, {
		params: { path: { user_id: 'user-7', limit_key: 'publications_monthly' } },
		body: { amount: 20, note: 'launch partner' }
	});
	// Zero removes the adjustment; it carries no reason or end date.
	expect(put).toHaveBeenNthCalledWith(2, path, {
		params: { path: { user_id: 'user-7', limit_key: 'social_accounts' } },
		body: { amount: 0 }
	});
	expect(put).toHaveBeenNthCalledWith(3, path, {
		params: { path: { user_id: 'user-7', limit_key: 'media_bytes_stored' } },
		body: { amount: 2_500_000_000, note: 'launch partner' }
	});
});

it('says so when the user has no organization to adjust', async () => {
	const { put } = setup([], 404);
	await expect
		.element(
			page.getByText(
				'This user has not created an organization yet, so there is nothing to adjust.'
			)
		)
		.toBeVisible();
	await expect.element(save()).not.toBeInTheDocument();
	expect(put).not.toHaveBeenCalled();
});
