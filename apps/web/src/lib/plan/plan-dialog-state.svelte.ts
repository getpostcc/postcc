// The plan dialog opens from two places: the plan page, and a post, a schedule
// or a reply that the server refused because no plan is running (plan-gate.ts).
// In the second case the request waits here, and goes out by itself once the
// plan has started.
import { forgetSend } from './kept-send.ts';
import type { PlanOrder } from './plans.ts';

/** What waits to go out, so the dialog can show it. */
export interface WaitingSend {
	/** The post, when it is one. A reply or a message has none. */
	publicationId?: string;
	kind: 'now' | 'schedule' | 'reply';
	/** What sends the same post again after the page was loaded anew (kept-send.ts). */
	again?: { key: string; revision: number };
}

type Step = { kind: 'plans' } | { kind: 'pay'; order: PlanOrder };

let open = $state(false);
let step = $state.raw<Step>({ kind: 'plans' });
let picked = $state.raw<PlanOrder | undefined>();
let sending = $state.raw<WaitingSend | undefined>();
let byPostingPlan = $state(false);
let waiting: ((started: boolean) => void)[] = [];
let hosts = 0;
// Between paying and the plan running, closing the dialog calls nothing off.
let confirming = $state(false);

function answer(started: boolean) {
	const asked = waiting;
	waiting = [];
	forgetSend();
	for (const resolve of asked) resolve(started);
}

export const planDialog = {
	get open() {
		return open;
	},
	set open(value: boolean) {
		if (value === open) return;
		open = value;
		if (!value && !confirming) answer(false);
	},
	get step() {
		return step;
	},
	/** The plan and period chosen so far; kept when the dialog goes back a step. */
	get picked() {
		return picked;
	},
	set picked(order: PlanOrder | undefined) {
		picked = order;
	},
	get sending() {
		return sending;
	},
	/** Whether the waiting post takes the next free time of a posting plan. */
	get byPostingPlan() {
		return byPostingPlan;
	},
	/** The composer says this before it schedules: the request itself only has a time. */
	set byPostingPlan(value: boolean) {
		byPostingPlan = value;
	},
	/** The dialog is on the page. Returns how to take it off again. */
	attach() {
		hosts += 1;
		return () => {
			hosts -= 1;
		};
	},
	/** Opens the dialog to choose a plan, with nothing waiting. */
	show(order?: PlanOrder) {
		forgetSend();
		sending = undefined;
		picked = order;
		step = { kind: 'plans' };
		open = true;
	},
	/** Asks for a plan: true once it runs, false when the dialog is closed without. */
	ask(send: WaitingSend): Promise<boolean> {
		if (!hosts) return Promise.resolve(false);
		if (!open) {
			forgetSend();
			sending = send;
			picked = undefined;
			step = { kind: 'plans' };
			open = true;
		}
		return new Promise((resolve) => {
			waiting = [...waiting, resolve];
		});
	},
	pay(order: PlanOrder) {
		picked = order;
		step = { kind: 'pay', order };
	},
	back() {
		step = { kind: 'plans' };
	},
	/** Whether a payment went through and its plan is starting. */
	get confirming() {
		return confirming;
	},
	set confirming(value: boolean) {
		confirming = value;
		if (!value && !open) answer(false);
	},
	/** The plan runs: what waited goes out, and the dialog closes. */
	started() {
		confirming = false;
		answer(true);
		open = false;
	}
};
