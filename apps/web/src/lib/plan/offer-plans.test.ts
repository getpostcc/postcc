import { afterEach, describe, expect, it, vi } from 'vitest';
import { billingQueryAPI } from '#lib/query/billing.ts';
import { queryClient } from '#lib/query/client.ts';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
import { offerPlans } from './checkout.ts';
import { planDialog } from './plan-dialog-state.svelte.ts';

type Offer = Awaited<ReturnType<typeof billingQueryAPI.getPlanOffer>>;

describe('a link that starts a plan', () => {
	afterEach(() => {
		planDialog.open = false;
		workspaceCtx.currentWorkspace = null;
		queryClient.clear();
		vi.restoreAllMocks();
	});

	function plansOnSale(onSale: boolean) {
		// SAFETY: Opening the dialog reads only the workspace's id.
		workspaceCtx.currentWorkspace = { id: 'ws-1' } as typeof workspaceCtx.currentWorkspace;
		// SAFETY: Opening the dialog reads only whether plans are sold.
		const offer = { on_sale: onSale } as Offer;
		return vi.spyOn(billingQueryAPI, 'getPlanOffer').mockResolvedValue(offer);
	}

	it('opens nothing while no plan is sold', async () => {
		const asked = plansOnSale(false);
		await offerPlans({ plan: 'team', period: 'annual' });
		expect(asked).toHaveBeenCalledOnce();
		expect(planDialog.open).toBe(false);
	});

	it('opens the dialog on the chosen plan once plans are sold', async () => {
		plansOnSale(true);
		await offerPlans({ plan: 'team', period: 'annual' });
		expect(planDialog.open).toBe(true);
		expect(planDialog.picked).toEqual({ plan: 'team', period: 'annual' });
	});
});
