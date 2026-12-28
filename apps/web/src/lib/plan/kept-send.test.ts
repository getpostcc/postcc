import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { registerQueryAuthorizationBoundary } from '#lib/query/authorization-boundary.ts';
import { forgetSend, keepSend, keptSend } from './kept-send.ts';
import { planDialog } from './plan-dialog-state.svelte.ts';

const send = {
	attemptId: 'attempt-1',
	workspaceId: 'ws-1',
	publicationId: 'post-1',
	kind: 'now',
	key: 'key-1',
	revision: 3
} as const;

function signedInAs(userID: string) {
	return registerQueryAuthorizationBoundary({
		captureIdentity: () => ({ userID, epoch: 1 }),
		settleUnauthorized: () => {}
	});
}

describe('a post that waits for a plan while the page is loaded anew', () => {
	let signOut = () => {};
	beforeEach(() => {
		const kept = new Map<string, string>();
		vi.stubGlobal('sessionStorage', {
			getItem: (key: string) => kept.get(key) ?? null,
			setItem: (key: string, value: string) => kept.set(key, value),
			removeItem: (key: string) => kept.delete(key)
		});
		signOut = signedInAs('user-1');
	});
	afterEach(() => {
		signOut();
		vi.unstubAllGlobals();
		vi.useRealTimers();
	});

	it('is still there for the person who sent it', () => {
		keepSend(send);
		expect(keptSend()).toMatchObject({ ...send, userId: 'user-1' });
	});

	it('is not sent for the next person signed in', () => {
		keepSend(send);
		signOut();
		signOut = signedInAs('user-2');
		expect(keptSend()).toBeUndefined();
	});

	it('is given up after an hour', () => {
		vi.useFakeTimers();
		keepSend(send);
		vi.advanceTimersByTime(61 * 60_000);
		expect(keptSend()).toBeUndefined();
	});

	it('is forgotten once the dialog is closed or opened again', () => {
		const leave = planDialog.attach();
		planDialog.show();
		keepSend(send);
		planDialog.open = false;
		expect(keptSend()).toBeUndefined();

		keepSend(send);
		void planDialog.ask({ publicationId: 'post-1', kind: 'now' });
		expect(keptSend()).toBeUndefined();
		planDialog.open = false;
		leave();
	});

	it('survives a store somebody else wrote to', () => {
		sessionStorage.setItem('openpost:post-waiting-for-plan', '{broken');
		expect(keptSend()).toBeUndefined();
		forgetSend();
	});
});
