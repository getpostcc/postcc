import { afterEach, expect, it, vi } from 'vitest';
import { QueryClientProvider } from '@tanstack/svelte-query';
import { page } from 'vitest/browser';
import { cleanup, render } from 'vitest-browser-svelte';
import { client } from '#lib/api/client.ts';
import { queryClient } from '#lib/query/client.ts';
import type { Collection } from '#lib/query/collections.ts';
import CollectionLibrary from './collection-library.svelte';
import PostCollectionsControl from './post-collections-control.svelte';
import '../../routes/layout.css';

afterEach(() => {
	cleanup();
	vi.restoreAllMocks();
	queryClient.clear();
});

function collection(id: string, name: string): Collection {
	return {
		id,
		workspace_id: 'workspace-1',
		name,
		description: '',
		color: '',
		media_count: 0,
		post_count: 0,
		created_at: '2026-12-16T00:00:00Z',
		updated_at: '2026-12-16T00:00:00Z'
	};
}

const never = () => new Promise<never>(() => undefined);
const withQueries = { wrapper: QueryClientProvider, wrapperProps: { client: queryClient } };

it('closes the editor once the server saves a collection, without waiting for refetches', async () => {
	let listReads = 0;
	vi.spyOn(client, 'GET').mockImplementation(async (path: string) => {
		if (path === '/workspaces/{workspace_id}/collections' && listReads++ === 0)
			return {
				response: new Response(),
				data: { can_edit: true, collections: [collection('c1', 'Candy Tile Match')] }
			};
		// Refetches after the save stay pending, as on a slow connection.
		return never();
	});
	const post = vi.spyOn(client, 'POST').mockResolvedValue({
		response: new Response(),
		data: collection('c2', 'Pizza Baron')
	});

	render(CollectionLibrary, { workspaceId: 'workspace-1' }, withQueries);
	await page.getByRole('button', { name: 'New collection' }).click();
	await page.getByLabelText('Collection name').fill('Pizza Baron');
	await page.getByRole('button', { name: 'Save', exact: true }).click();

	await expect.element(page.getByRole('dialog')).not.toBeInTheDocument();
	expect(post).toHaveBeenCalledOnce();
	await expect
		.element(page.getByRole('navigation', { name: 'Collections' }).getByText('Pizza Baron'))
		.toBeVisible();
});

it('saves a new post before filing it and keeps media collections fixed', async () => {
	vi.spyOn(client, 'GET').mockImplementation(async (path: string) => ({
		response: new Response(),
		data:
			path === '/workspaces/{workspace_id}/collections'
				? {
						can_edit: true,
						collections: [collection('c1', 'Penguin Jam'), collection('c2', 'Pizza Baron')]
					}
				: { collection_ids: ['c2'], inherited_collection_ids: ['c2'] }
	}));
	const put = vi.spyOn(client, 'PUT').mockResolvedValue({
		response: new Response(),
		data: { collection_ids: ['c1'], inherited_collection_ids: [] }
	});
	const ensurePublication = vi.fn(async () => 'post-1');

	render(
		PostCollectionsControl,
		{ workspaceId: 'workspace-1', publicationId: '', ensurePublication },
		withQueries
	);
	await page.getByRole('checkbox').first().click();

	await vi.waitFor(() =>
		expect(put).toHaveBeenCalledWith(
			'/workspaces/{workspace_id}/publications/{publication_id}/collections',
			{
				params: { path: { workspace_id: 'workspace-1', publication_id: 'post-1' } },
				body: { collection_ids: ['c1'] }
			}
		)
	);
	expect(ensurePublication).toHaveBeenCalledOnce();

	// A collection reached through the post's media is shown but cannot be unticked here.
	cleanup();
	render(
		PostCollectionsControl,
		{ workspaceId: 'workspace-1', publicationId: 'post-2', ensurePublication },
		withQueries
	);
	const viaMedia = page.getByRole('listitem').filter({ hasText: 'Pizza Baron' });
	await expect.element(viaMedia.getByText('Through its media')).toBeVisible();
	await expect.element(viaMedia.getByRole('checkbox')).toBeDisabled();
	await expect.element(viaMedia.getByRole('checkbox')).toBeChecked();
});
