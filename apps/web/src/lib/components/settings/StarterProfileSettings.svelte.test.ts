import { afterEach, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-svelte';
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { queryClient } from '#lib/query/client.ts';
import StarterProfileSettings from './StarterProfileSettings.svelte';
import '../../../routes/layout.css';

type StarterTasks = components['schemas']['StarterTasksResponse'];

afterEach(() => {
	vi.restoreAllMocks();
	queryClient.clear();
});

const tasks = (profile: StarterTasks['profile']): StarterTasks => ({
	profile,
	rewards: true,
	day: 9,
	tasks: [],
	draft_id: '',
	paid: []
});

it('shows the stored answers and saves a changed one together with the other', async () => {
	vi.spyOn(client, 'GET').mockResolvedValue({
		data: tasks({ answered: true, content_kind: 'short_video', team_use: 'solo' }),
		response: new Response()
	});
	const put = vi.spyOn(client, 'PUT').mockResolvedValue({
		data: tasks({ answered: true, content_kind: 'short_video', team_use: 'team' }),
		response: new Response()
	});
	render(StarterProfileSettings, { workspaceId: 'workspace-1' });

	const content = page.getByRole('button', { name: 'What do you mostly post?' });
	const team = page.getByRole('button', { name: 'Who posts here?' });
	await expect.element(content).toHaveTextContent('Short videos');
	await expect.element(team).toHaveTextContent('Just me');
	// The free plan pays a team's seat when the answer first says team.
	await expect
		.element(page.getByText('A team gets one more member seat, to invite a colleague.'))
		.toBeVisible();

	await team.click();
	await page.getByRole('option', { name: 'A team', exact: true }).click();

	await expect.poll(() => put.mock.calls.length).toBe(1);
	expect(put).toHaveBeenCalledWith('/workspaces/{id}/starter-profile', {
		params: { path: { id: 'workspace-1' } },
		body: { content_kind: 'short_video', team_use: 'team' }
	});
	await expect.element(team).toHaveTextContent('A team');
	await expect
		.element(page.getByText('A team gets one more member seat, to invite a colleague.'))
		.not.toBeInTheDocument();
});

it('reads skipped questions as not chosen', async () => {
	vi.spyOn(client, 'GET').mockResolvedValue({
		data: tasks({ answered: true, content_kind: '', team_use: '' }),
		response: new Response()
	});
	render(StarterProfileSettings, { workspaceId: 'workspace-2' });

	await expect
		.element(page.getByRole('button', { name: 'What do you mostly post?' }))
		.toHaveTextContent('Not chosen');
	await expect
		.element(page.getByRole('button', { name: 'Who posts here?' }))
		.toHaveTextContent('Not chosen');
});
