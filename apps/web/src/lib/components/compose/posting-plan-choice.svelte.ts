import {
	postingPlanPlacementQueryOptions,
	postingPlansQueryOptions
} from '@openpost/query-catalog';
import { createQuery } from '@tanstack/svelte-query';
import { m } from '#lib/paraglide/messages.js';
import { postingPlanQueryAPI } from '#lib/query/scheduling.ts';
import { queryClient } from '#lib/query/client.ts';
import { slotFromPlacement, type PostingPlanSlot } from '#lib/posting-plan-rows.ts';

export const DEFAULT_POSTING_PLAN_ID = 'default';

export interface PostingPlanChoiceHost {
	readonly workspaceId: string;
	readonly accountIds: readonly string[];
	readonly publicationId: string;
	/** False while the post cannot be placed, for example when it is already scheduled. */
	readonly enabled: boolean;
}

export interface PostingPlanOption {
	readonly id: string;
	readonly name: string;
}

export function postingPlanName(plan: { default: boolean; name: string }): string {
	return plan.default ? m.posting_plan_default_name() : plan.name;
}

// The publish page's "By posting plan" choice: which plan, and the next free
// time it gives the selected accounts.
export class PostingPlanChoice {
	readonly #host: PostingPlanChoiceHost;
	#chosen = $state('');
	readonly #plans;
	readonly #placement;

	constructor(host: PostingPlanChoiceHost) {
		// The queries read the host, so it is set before they are created.
		this.#host = host;
		this.#plans = createQuery(() => ({
			...postingPlansQueryOptions(postingPlanQueryAPI, this.#host.workspaceId),
			enabled: this.#host.enabled && Boolean(this.#host.workspaceId)
		}));
		this.#placement = createQuery(() => ({
			...postingPlanPlacementQueryOptions(postingPlanQueryAPI, this.#host.workspaceId, {
				planId: this.planId,
				accountIds: this.#host.accountIds,
				excludePostId: this.#host.publicationId
			}),
			// The next free time changes as time passes, so the label follows it.
			refetchInterval: 60_000,
			enabled:
				this.#host.enabled && Boolean(this.#host.workspaceId) && this.#host.accountIds.length > 0
		}));
	}

	get options(): PostingPlanOption[] {
		return (this.#plans.data?.plans ?? []).map((plan) => ({
			id: plan.id,
			name: postingPlanName(plan)
		}));
	}

	/** The chosen plan, or the default one when the chosen plan is gone. */
	get planId(): string {
		const ids = (this.#plans.data?.plans ?? []).map((plan) => plan.id);
		return this.#chosen && ids.includes(this.#chosen) ? this.#chosen : DEFAULT_POSTING_PLAN_ID;
	}

	set planId(id: string) {
		this.#chosen = id;
	}

	/** The next free time for the selected accounts, when it is known. */
	get slot(): PostingPlanSlot | undefined {
		return this.#placement.data ? slotFromPlacement(this.#placement.data) : undefined;
	}

	/** The plan has no times yet and the usual 8:00, 12:00 and 18:00 are used. */
	get customary(): boolean {
		return Boolean(this.#placement.data?.customary);
	}

	/** Reads the next free time again, so a post never takes a time another one just took. */
	async place(): Promise<PostingPlanSlot | undefined> {
		const options = postingPlanPlacementQueryOptions(postingPlanQueryAPI, this.#host.workspaceId, {
			planId: this.planId,
			accountIds: this.#host.accountIds,
			excludePostId: this.#host.publicationId
		});
		const placement = await queryClient.fetchQuery({ ...options, staleTime: 0 });
		return slotFromPlacement(placement);
	}
}
