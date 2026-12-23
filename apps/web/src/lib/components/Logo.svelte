<script lang="ts">
	import type { AppBrandingProfile } from '@openpost/query-catalog';
	import { appBranding } from '#lib/app-branding.svelte.ts';
	interface Props {
		class?: string;
		width?: number;
		height?: number;
		showText?: boolean;
		decorative?: boolean;
		branding?: AppBrandingProfile;
	}

	let {
		class: className = '',
		width = 100,
		height = 28,
		showText = false,
		decorative = false,
		branding
	}: Props = $props();
	const size = $derived(Math.min(width, height));
	const profile = $derived(branding ?? appBranding.profile);
	let failed = $state<string[]>([]);
	const imageURL = $derived(
		profile.logo?.url && !failed.includes(profile.logo.url) ? profile.logo.url : undefined
	);
</script>

<div class="flex max-w-full min-w-0 items-center gap-2 {className}">
	{#if imageURL}
		<img
			src={imageURL}
			alt={decorative || showText ? '' : profile.display_name}
			aria-hidden={decorative ? 'true' : undefined}
			width={size}
			height={size}
			style:height={`${size}px`}
			style:max-width={`${size}px`}
			class="min-w-0 shrink-0 object-contain"
			onerror={() => {
				if (imageURL) failed = [...failed, imageURL];
			}}
		/>
	{:else}
		<!-- The PostCC mark, as the website draws it: a tile in the theme's accent
		with a speech bubble (type a task) and a check mark in it (the task is done). -->
		<svg
			xmlns="http://www.w3.org/2000/svg"
			viewBox="0 0 512 512"
			width={size}
			height={size}
			role={decorative || showText ? undefined : 'img'}
			aria-label={decorative || showText ? undefined : profile.display_name}
			aria-hidden={decorative || showText ? 'true' : undefined}
			class="h-auto max-w-full shrink-0"
		>
			<rect width="512" height="512" rx="104" fill="var(--action-focal)" />
			<path
				fill="#fff"
				d="M145 133h222a56 56 0 0 1 56 56v124a56 56 0 0 1-56 56H198l-59 57a7 7 0 0 1-12-6l11-51a56 56 0 0 1-49-56V189a56 56 0 0 1 56-56z"
			/>
			<path
				fill="none"
				stroke="var(--action-focal)"
				stroke-width="37"
				stroke-linecap="round"
				stroke-linejoin="round"
				d="M188 256l44 46 92-96"
			/>
		</svg>
	{/if}
	{#if showText}
		<span
			class="truncate font-brand leading-none font-semibold tracking-[-0.02em] text-sidebar-foreground"
			>{profile.display_name}</span
		>
	{/if}
</div>
