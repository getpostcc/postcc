<!--
	Plan and usage. An organization on the free plan sees its limits and usage;
	any other sees the billing page.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import {
		registerSettingsInitialLoad,
		SETTINGS_INITIAL_LOAD_PARTICIPANT
	} from '#lib/settings-initial-load.svelte.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';
	import BillingSettingsTab from './BillingSettingsTab.svelte';
	import FreePlanSettings from './FreePlanSettings.svelte';

	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const allowanceQuery = createQuery(() => workspaceAllowanceQuery(workspaceId));
	const free = $derived(allowanceQuery.data?.planId === 'free');
	// Which page this is has to be known before anything shows. The billing page reports its own
	// loading once it is the one mounted.
	const deciding = $derived(Boolean(workspaceId) && allowanceQuery.isPending);
	const reportInitialLoad = registerSettingsInitialLoad(SETTINGS_INITIAL_LOAD_PARTICIPANT.billing);
	$effect(() => {
		if (free) reportInitialLoad(false);
	});
</script>

{#if free && allowanceQuery.data}
	<FreePlanSettings allowance={allowanceQuery.data} {workspaceId} />
{:else if !deciding}
	<BillingSettingsTab />
{/if}
