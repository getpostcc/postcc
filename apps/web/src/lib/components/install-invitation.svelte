<!--
	A one-time invitation to install PostCC, shown after sign-in on desktop and
	phone. Browsers with an install prompt get an Install action; iPhone and iPad
	have none, so they get the Share → Add to Home Screen steps instead.
-->
<script lang="ts">
	import { onMount } from 'svelte';
	import { m } from '#lib/paraglide/messages.js';
	import { canInstallApp, installApp } from '#lib/pwa/install.ts';
	import { dismissToast, showToast } from '#lib/toast.ts';

	const invitationKey = 'openpost:install-invitation-seen';
	// Let the first page settle before anything slides in.
	const invitationDelay = 2_500;

	function claimInvitation(): boolean {
		try {
			if (localStorage.getItem(invitationKey)) return false;
			localStorage.setItem(invitationKey, '1');
			return true;
		} catch {
			// Without durable dismissal storage, keep installation in the account menu.
			return false;
		}
	}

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

	async function install() {
		try {
			await installApp();
		} catch {
			showToast(m.pwa_install_failed(), 'error');
		}
	}

	onMount(() => {
		let invitation: string | number | undefined;
		let unsubscribe = () => {};
		const timer = setTimeout(() => {
			if (installedAlready()) return;
			if (appleTouchDevice()) {
				if (!claimInvitation()) return;
				invitation = showToast(m.pwa_install_home_screen_title(), 'neutral', {
					id: 'pwa-install',
					description: m.pwa_install_home_screen_steps(),
					duration: 15_000,
					closeButton: true
				});
				return;
			}
			unsubscribe = canInstallApp.subscribe((available) => {
				if (!available) {
					if (invitation !== undefined) dismissToast(invitation);
					return;
				}
				if (invitation !== undefined || !claimInvitation()) return;
				const phone = !window.matchMedia('(min-width: 768px)').matches;
				invitation = showToast(m.pwa_install_title(), 'neutral', {
					id: 'pwa-install',
					description: phone ? m.pwa_install_phone_description() : m.pwa_install_description(),
					duration: 12_000,
					closeButton: true,
					actionLabel: m.pwa_install_action(),
					onAction: install
				});
			});
		}, invitationDelay);
		return () => {
			clearTimeout(timer);
			unsubscribe();
			if (invitation !== undefined) dismissToast(invitation);
		};
	});
</script>
