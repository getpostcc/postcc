import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createSettlingApiClient } from '#lib/api/client.ts';
import { planDialog, type WaitingSend } from './plan-dialog-state.svelte.ts';

const refusal = () =>
	new Response(JSON.stringify({ status: 402, code: 'plan_required', detail: 'Choose a plan' }), {
		status: 402,
		headers: { 'Content-Type': 'application/problem+json' }
	});
const accepted = () => Response.json({ publication_id: 'post-1' });

interface Sent {
	url: string;
	key: string | null;
	body: string;
}

/** An API client whose server gives these answers in turn, and what it was sent. */
function server(...answers: (() => Response)[]) {
	const sent: Sent[] = [];
	const client = createSettlingApiClient(async (input) => {
		const request = new Request(input);
		sent.push({
			url: new URL(request.url).pathname,
			key: request.headers.get('Idempotency-Key'),
			body: await request.text()
		});
		return (answers[sent.length - 1] ?? accepted)();
	});
	return { client, sent };
}

/** Somebody in front of the plan dialog, and what it told them is waiting. */
function person(choice: 'pays' | 'closes it') {
	const shown: (WaitingSend | undefined)[] = [];
	void vi
		.waitFor(() => expect(planDialog.open).toBe(true))
		.then(() => {
			shown.push(planDialog.sending);
			if (choice === 'pays') planDialog.started();
			else planDialog.open = false;
		})
		// Where nothing is refused the dialog never opens.
		.catch(() => undefined);
	return shown;
}

const publish = { params: { path: { id: 'post-1' } }, body: { expected_revision: 3 } };

describe('sending without a plan', () => {
	let leave = () => {};
	beforeEach(() => {
		vi.stubGlobal('window', { location: { origin: 'https://openpost.test' } });
		leave = planDialog.attach();
	});
	afterEach(() => {
		leave();
		vi.unstubAllGlobals();
	});

	it('sends the same request again once the plan runs', async () => {
		const shown = person('pays');
		const { client, sent } = server(refusal, accepted);

		const result = await client.POST('/publications/{id}/publish-now', publish);

		expect(result.error).toBeUndefined();
		expect(result.response.status).toBe(200);
		expect(shown).toEqual([
			{ publicationId: 'post-1', kind: 'now', again: { key: sent[0].key, revision: 3 } }
		]);
		expect(planDialog.open).toBe(false);
		expect(sent).toHaveLength(2);
		// Under one key the server counts both as one request, so nothing goes out twice.
		expect(sent[0].key).toMatch(/^[0-9a-f-]{36}$/);
		expect(sent[1]).toEqual(sent[0]);
		expect(JSON.parse(sent[1].body)).toEqual({ expected_revision: 3 });
	});

	it('gives the refusal back when the dialog is closed', async () => {
		const shown = person('closes it');
		const { client, sent } = server(refusal);

		const result = await client.POST('/publications/{id}/schedule', publish);

		expect(result.error).toMatchObject({ code: 'plan_required' });
		expect(shown).toMatchObject([{ publicationId: 'post-1', kind: 'schedule' }]);
		expect(sent).toHaveLength(1);
	});

	it('asks for replies too', async () => {
		const shown = person('pays');
		const { client, sent } = server(refusal, accepted);

		await client.POST('/engagement/{item_id}/actions', {
			params: { path: { item_id: 'comment-1' } },
			body: {
				action: 'reply',
				message: 'Thanks!',
				workspace_id: 'ws-1',
				client_operation_id: 'reply-1'
			}
		});

		expect(shown).toEqual([{ kind: 'reply' }]);
		expect(sent).toHaveLength(2);
		expect(sent[1].body).toBe(sent[0].body);
	});

	it('leaves every other answer alone', async () => {
		const full = () =>
			Response.json({ status: 402, code: 'limit_reached', detail: 'No room' }, { status: 402 });
		const { client, sent } = server(full, accepted);

		const refused = await client.POST('/publications/{id}/schedule', publish);
		const sentOnce = await client.POST('/publications/{id}/schedule', publish);

		expect(refused.error).toMatchObject({ code: 'limit_reached' });
		expect(sentOnce.error).toBeUndefined();
		expect(planDialog.open).toBe(false);
		expect(sent).toHaveLength(2);
		expect(sent[1].key).not.toBe(sent[0].key);
	});

	it('hands the refusal over where there is no dialog, as on a page without the app around it', async () => {
		leave();
		const { client, sent } = server(refusal);

		const result = await client.POST('/publications/{id}/publish-now', publish);
		leave = planDialog.attach();

		expect(result.error).toMatchObject({ code: 'plan_required' });
		expect(sent).toHaveLength(1);
	});
});
