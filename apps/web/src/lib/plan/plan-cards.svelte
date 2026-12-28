<!-- The three plans to choose from, paid by the month or by the year. -->
<script lang="ts">
	import { yearlyMonthsFree } from '@openpost/plan-catalog';
	import * as RadioGroup from '@openpost/ui/components/radio-group';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { planName } from '#lib/instance-user-plan.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		asPlanID,
		billingPeriods,
		dollars,
		periodPrice,
		planLines,
		plans,
		type BillingPeriod,
		type HostedPlanID
	} from './plans.ts';

	let {
		planID = $bindable(),
		period = $bindable(),
		suggested,
		current
	}: {
		planID: HostedPlanID;
		period: BillingPeriod;
		/** The smallest plan with room for what is in use. */
		suggested?: HostedPlanID;
		/** The plan that runs now. */
		current?: HostedPlanID;
	} = $props();
</script>

<div
	class="mx-auto grid w-full max-w-sm grid-cols-2 rounded-full bg-muted p-1"
	role="group"
	aria-label={m.checkout_billing_period()}
>
	{#each billingPeriods as option (option)}
		<button
			type="button"
			class={[
				'min-h-10 rounded-full px-3 text-sm font-semibold transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none sm:text-base',
				period === option ? 'bg-card shadow-sm' : 'text-muted-foreground'
			]}
			aria-pressed={period === option}
			onclick={() => (period = option)}
		>
			{#if option === 'annual'}
				{m.checkout_annual()}
				<span class="ms-0.5 text-[13px] whitespace-nowrap text-primary sm:text-sm"
					>{m.plan_pick_months_free({ months: String(yearlyMonthsFree) })}</span
				>
			{:else}
				{m.checkout_monthly()}
			{/if}
		</button>
	{/each}
</div>

<RadioGroup.Root
	bind:value={() => planID, (value) => (planID = asPlanID(value) ?? planID)}
	class="min-w-0 sm:grid-cols-3"
	aria-label={m.common_plan()}
>
	{#each plans as plan (plan.id)}
		{@const selected = plan.id === planID}
		{@const lines = planLines(plan)}
		<label
			class={[
				'relative grid cursor-pointer rounded-xl border p-4 ring-inset has-focus-visible:ring-2 has-focus-visible:ring-ring max-sm:grid-cols-[auto_minmax(0,1fr)_auto] max-sm:items-center max-sm:gap-x-3 sm:content-start sm:p-5',
				selected ? 'border-primary bg-primary/5 ring-1 ring-primary' : 'hover:border-foreground/25'
			]}
			data-plan={plan.id}
		>
			<!-- Its own position would take a cell of the card's grid. -->
			<span class="sr-only"><RadioGroup.Item value={plan.id} /></span>
			<span
				class={[
					'grid size-5 shrink-0 place-items-center rounded-full sm:absolute sm:end-4 sm:top-5 sm:size-6',
					selected ? 'bg-primary text-primary-foreground' : 'border-2 border-border'
				]}
				aria-hidden="true"
			>
				{#if selected}<ThemeIcon role="check" class="size-3.5 sm:size-4" />{/if}
			</span>
			<span class="min-w-0">
				<span class="flex flex-wrap items-center gap-x-2 gap-y-1 sm:pe-7">
					<span class="text-base font-bold sm:text-xl">{planName(plan.id)}</span>
					{#if plan.id === current || plan.id === suggested}
						<span
							class="rounded-md bg-primary/12 px-1.5 py-0.5 text-xs font-semibold text-primary sm:text-[13px]"
							>{plan.id === current ? m.settings_current_plan() : m.plan_pick_enough()}</span
						>
					{/if}
				</span>
				<span class="mt-0.5 block text-[13px] text-muted-foreground sm:hidden">
					{lines[0]} · {plan.limits.team_members === undefined
						? m.plan_pick_team_short()
						: lines[1]}
				</span>
			</span>
			<span class="text-end sm:mt-1.5 sm:text-start">
				<span class="whitespace-nowrap">
					<span class="text-xl font-bold sm:text-3xl">{dollars(periodPrice(plan, period))}</span
					><span class="ms-0.5 text-[13px] text-muted-foreground sm:text-base"
						>{period === 'annual'
							? m.purchase_choice_per_year()
							: m.settings_price_per_month()}</span
					>
				</span>
				{#if period === 'annual'}
					<span class="block text-xs text-muted-foreground sm:text-sm"
						>{m.plan_pick_year_as_month({ price: dollars(plan.annual_price_usd / 12) })}</span
					>
				{/if}
			</span>
			<span class="mt-4 hidden gap-2.5 sm:grid">
				{#each lines as line (line)}
					<span class="flex gap-2.5 text-[15px] leading-6">
						<ThemeIcon role="check" class="mt-1 size-4 shrink-0 text-primary" />{line}
					</span>
				{/each}
			</span>
		</label>
	{/each}
</RadioGroup.Root>
