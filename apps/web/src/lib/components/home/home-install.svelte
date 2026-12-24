<!--
	How to keep PostCC on this device like any other app. It sits last on Home,
	in the page and not over it, and stays away once closed. Browsers that can
	install get a button; iPhone and iPad have none, so they get the steps.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';
	import { canInstallApp, installApp } from '#lib/pwa/install.ts';
	import { readLocalStorage, writeLocalStorage } from '#lib/safe-storage.ts';
	import { showToast } from '#lib/toast.ts';

	const closedKey = 'openpost:install-invitation-seen';

	function installedAlready(): boolean {
		// SAFETY: `standalone` is Safari's own optional flag; other browsers leave it undefined.
		const appleStandalone = (navigator as Navigator & { standalone?: boolean }).standalone;
		return appleStandalone === true || window.matchMedia('(display-mode: standalone)').matches;
	}

	function appleTouchDevice(): boolean {
		// iPadOS reports a Mac; touch points tell them apart.
		return (
			/iPhone|iPad|iPod/.test(navigator.userAgent) ||
			(/Macintosh/.test(navigator.userAgent) && navigator.maxTouchPoints > 1)
		);
	}

	const apple = appleTouchDevice();
	const phone = !window.matchMedia('(min-width: 768px)').matches;
	let closed = $state(readLocalStorage(closedKey) !== null || installedAlready());

	function close() {
		closed = true;
		writeLocalStorage(closedKey, '1');
	}

	async function install() {
		try {
			await installApp();
			close();
		} catch {
			showToast(m.pwa_install_failed(), 'error');
		}
	}
</script>

{#if !closed && (apple || $canInstallApp)}
	<section
		class="flex items-start gap-3 rounded-xl border bg-card p-4 md:p-5"
		aria-labelledby="home-install-title"
		data-testid="home-install"
	>
		<div class="min-w-0 flex-1">
			<h2 id="home-install-title" class="font-semibold">
				{apple ? m.pwa_install_home_screen_title() : m.pwa_install_title()}
			</h2>
			<p class="mt-1 text-sm text-muted-foreground">
				{apple
					? m.pwa_install_home_screen_steps()
					: phone
						? m.pwa_install_phone_description()
						: m.pwa_install_description()}
			</p>
			{#if !apple}
				<Button variant="outline" class="mt-3 min-h-11 md:min-h-9" onclick={install}>
					{m.pwa_install_action()}
				</Button>
			{/if}
		</div>
		<Button
			variant="ghost"
			size="icon"
			class="-me-2 -mt-1 size-11 shrink-0 md:size-9"
			aria-label={m.common_dismiss()}
			title={m.common_dismiss()}
			onclick={close}
		>
			<ThemeIcon role="close" class="size-4" />
		</Button>
	</section>
{/if}
