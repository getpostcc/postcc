// Starting, ending and keeping a plan. The server talks to the payment
// provider; the browser only shows Paddle's payment form for the order the
// server opened.
import type { CheckoutSettings, Paddle, PaddleEventData } from '@paddle/paddle-js';
import {
	billingCheckoutConfigQueryOptions,
	billingQueryKeys,
	planOfferQueryOptions
} from '@openpost/query-catalog';
import { client } from '#lib/api/client.ts';
import type { components } from '#lib/api/types.js';
import { apiProblem } from '#lib/errors.ts';
import { getLocaleTag } from '#lib/i18n.ts';
import { m } from '#lib/paraglide/messages.js';
import { workspaceAllowanceKey } from '#lib/query/allowance.ts';
import { billingQueryAPI, invalidateBillingDependencies } from '#lib/query/billing.ts';
import { queryClient } from '#lib/query/client.ts';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
import { forgetSend, keptSend } from './kept-send.ts';
import { planDialog } from './plan-dialog-state.svelte.ts';
import type { PlanOrder } from './plans.ts';

export type Checkout = components['schemas']['BillingURLResponse'];

function answer<T>(result: { data?: T; error?: unknown; response?: Response }): T {
	if (result.error !== undefined || result.data === undefined) throw apiProblem(result);
	return result.data;
}

export async function startCheckout(workspaceId: string, order: PlanOrder): Promise<Checkout> {
	return answer(
		await client.POST('/billing/checkout', {
			body: { workspace_id: workspaceId, plan_id: order.plan, billing_period: order.period }
		})
	);
}

/** Opens the plan dialog for a link that starts a plan. While no plan is sold it stays shut. */
export async function offerPlans(order?: PlanOrder): Promise<void> {
	try {
		if (!workspaceCtx.currentWorkspace) await workspaceCtx.initialize();
		const workspaceId = workspaceCtx.currentWorkspace?.id ?? '';
		const offer = await queryClient.fetchQuery(planOfferQueryOptions(billingQueryAPI, workspaceId));
		if (!offer.on_sale) return;
	} catch {
		// The dialog asks again, and says what went wrong.
	}
	planDialog.show(order);
}

export type CheckoutAnswer = components['schemas']['ConsumeBillingCheckoutReturnOutputBody'];

/** Whether a paid checkout's plan runs. The server asks the payment provider itself. */
export async function checkoutStatus(attemptId: string): Promise<Partial<CheckoutAnswer>> {
	return answer(
		await client.GET('/billing/checkout/{attempt_id}/return', {
			params: { path: { attempt_id: attemptId } }
		})
	);
}

/** Why a payment did not start a plan, and what becomes of the money. */
export function refusedText(answer: Partial<CheckoutAnswer>): string {
	if (answer.refused === 'second_plan') {
		return answer.paid_back ? m.plan_pay_refused_second_paid() : m.plan_pay_refused_second_free();
	}
	if (answer.refused === 'trial_used' && !answer.paid_back) return m.plan_pay_refused_trial();
	return m.plan_pay_refused();
}

const RESUME_FOR = 60_000;
const RESUME_EVERY = 2000;

/**
 * Sends the post that waited for a plan when the page was loaded anew while
 * somebody paid. Returns the post once it was accepted; nothing when nothing
 * waited, nobody paid, or the plan dialog was opened again meanwhile.
 */
export async function resumeKeptSend(): Promise<string | undefined> {
	const kept = keptSend();
	if (!kept) return undefined;
	const until = Date.now() + RESUME_FOR;
	while (true) {
		const { status } = await checkoutStatus(kept.attemptId).catch(() => ({ status: 'pending' }));
		if (status === 'success') break;
		if (Date.now() > until || keptSend()?.key !== kept.key) return undefined;
		await new Promise((resolve) => setTimeout(resolve, RESUME_EVERY));
	}
	if (keptSend()?.key !== kept.key) return undefined;
	forgetSend();
	await refreshPlan(kept.workspaceId).catch(() => undefined);
	const post = {
		params: { path: { id: kept.publicationId } },
		headers: { 'Idempotency-Key': kept.key },
		body: { expected_revision: kept.revision }
	};
	const result =
		kept.kind === 'schedule'
			? await client.POST('/publications/{id}/schedule', post)
			: await client.POST('/publications/{id}/publish-now', post);
	if (result.error !== undefined) throw apiProblem(result);
	return kept.publicationId;
}

/** Reads the plan anew everywhere: its limits decide what every page allows. */
export async function refreshPlan(workspaceId: string): Promise<void> {
	const organizationID =
		workspaceCtx.workspaces.find((workspace) => workspace.id === workspaceId)?.organization_id ??
		'';
	await Promise.all([
		invalidateBillingDependencies(queryClient, { workspaceID: workspaceId, organizationID }),
		queryClient.invalidateQueries({ queryKey: workspaceAllowanceKey(workspaceId) }),
		queryClient.invalidateQueries({ queryKey: billingQueryKeys.offer(workspaceId) })
	]);
}

export async function cancelPlan(workspaceId: string): Promise<string> {
	const { ends_at: endsAt } = answer(
		await client.POST('/billing/cancel', { body: { workspace_id: workspaceId } })
	);
	await refreshPlan(workspaceId);
	return endsAt;
}

/** Ends an organization's plan today instead of with its period. */
export async function endPlanNow(organizationId: string): Promise<void> {
	answer(
		await client.POST('/billing/cancel', {
			body: { organization_id: organizationId, at_once: true }
		})
	);
	await Promise.all(
		workspaceCtx.workspaces
			.filter((workspace) => workspace.organization_id === organizationId)
			.map((workspace) => refreshPlan(workspace.id))
	);
}

export async function keepPlan(workspaceId: string): Promise<void> {
	const result = await client.POST('/billing/keep', { body: { workspace_id: workspaceId } });
	if (result.error !== undefined) throw apiProblem(result);
	await refreshPlan(workspaceId);
}

/** Paddle's name for the reader's language. It names Chinese scripts. */
export function paddleLocale(tag: string): string {
	if (tag === 'pt-BR') return tag;
	const [language = 'en'] = tag.split('-');
	return language === 'zh' ? 'zh-Hans' : language;
}

function formSettings(frame: string, dark: boolean): CheckoutSettings {
	return {
		displayMode: 'inline',
		variant: 'one-page',
		frameTarget: frame,
		frameInitialHeight: 450,
		// Paddle's page names no colour scheme: in a dark one the browser would
		// put white behind it.
		frameStyle:
			'width: 100%; min-width: 286px; background-color: transparent; border: none; color-scheme: light;',
		theme: dark ? 'dark' : 'light',
		locale: paddleLocale(getLocaleTag()),
		allowLogout: false,
		showAddTaxId: true
	};
}

const PADDLE_SCRIPT = 'https://cdn.paddle.com/paddle/v2/paddle.js';

/**
 * Puts Paddle's script on the page. Its own loader remembers a failure for
 * good, so without this a dropped connection would leave Try again without
 * effect until the page is loaded anew.
 */
function paddleScript(): Promise<void> {
	if ('PaddleBillingV1' in window) return Promise.resolve();
	return new Promise((resolve, reject) => {
		const script = document.createElement('script');
		script.src = PADDLE_SCRIPT;
		script.onload = () => resolve();
		script.onerror = () => {
			script.remove();
			reject(new DOMException('Paddle did not load', 'NetworkError'));
		};
		document.head.append(script);
	});
}

/** Loads Paddle's script and connects it to the account the server names. */
export async function loadPaddle(onEvent: (event: PaddleEventData) => void): Promise<Paddle> {
	const [config, { initializePaddle }] = await Promise.all([
		queryClient.fetchQuery(billingCheckoutConfigQueryOptions(billingQueryAPI)),
		import('@paddle/paddle-js'),
		paddleScript()
	]);
	const paddle = await initializePaddle({
		environment: config.environment,
		token: config.client_token,
		eventCallback: onEvent
	});
	if (!paddle) throw new Error('Paddle did not load');
	return paddle;
}

/** Shows the payment form for an order in the element with `frame` as its class. */
export function openPaddle(
	paddle: Paddle,
	options: { frame: string; dark: boolean; transactionId: string; email: string }
): void {
	paddle.Checkout.open({
		transactionId: options.transactionId,
		customer: { email: options.email },
		settings: formSettings(options.frame, options.dark)
	});
}

/** Opens an order over the page, as Paddle's own links to a payment do. */
export function openPaddleOverlay(paddle: Paddle, transactionId: string): void {
	paddle.Checkout.open({
		transactionId,
		settings: {
			displayMode: 'overlay',
			variant: 'one-page',
			theme: 'light',
			locale: paddleLocale(getLocaleTag())
		}
	});
}
