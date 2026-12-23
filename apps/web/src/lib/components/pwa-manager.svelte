<script lang="ts">
	import { onMount } from 'svelte';
	import { dev } from '$app/env';
	import { listenForAppInstallation } from '#lib/pwa/install.ts';
	import { captureClientException } from '@openpost/telemetry';

	onMount(() => {
		const stopListening = listenForAppInstallation();
		if (!dev) {
			void import('virtual:pwa-register')
				.then(({ registerSW }) => {
					registerSW({
						immediate: true,
						onRegisteredSW: () => {
							// Workers before 2026-09 kept query-bearing pages in this cache. Current
							// workers never write it; if an older worker still in control recreates
							// it, a later app load deletes it again.
							void caches.delete('openpost-pages-1').catch(() => undefined);
						},
						onRegisterError: (error) => captureClientException(error, { operation: 'pwa_register' })
					});
				})
				.catch((error) => captureClientException(error, { operation: 'pwa_register' }));
		}
		return () => {
			stopListening();
		};
	});
</script>
