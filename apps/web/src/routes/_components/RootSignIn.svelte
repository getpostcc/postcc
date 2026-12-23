<script lang="ts">
	import { resolve } from '$app/paths';
	import { m } from '#lib/paraglide/messages.js';
	import { Button } from '@openpost/ui/components/button';
	import { createQuery } from '@tanstack/svelte-query';
	import { authConfigurationQueryOptions } from '@openpost/query-catalog';
	import { authQueryAPI } from '#lib/query/auth.ts';

	// The same rule as the sign-in page: a closed instance offers no way to sign up,
	// and while there is a waitlist the button says so.
	const configuration = createQuery(() => authConfigurationQueryOptions(authQueryAPI));
	const waitlist = $derived(Boolean(configuration.data?.waitlist_enabled));
	const registration = $derived(
		!configuration.data || configuration.data.registration_enabled || waitlist
	);
</script>

<div class={['grid gap-2', registration && 'sm:grid-cols-2']}>
	<Button href={resolve('/login')} class="min-h-11 w-full">{m.common_sign_in()}</Button>
	{#if registration}
		<Button href={resolve('/register')} variant="outline" class="min-h-11 w-full"
			>{waitlist ? m.waitlist_submit() : m.common_create_account()}</Button
		>
	{/if}
</div>
