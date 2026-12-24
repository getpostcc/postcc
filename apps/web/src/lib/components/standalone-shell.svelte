<script lang="ts">
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import type { Snippet } from 'svelte';
	import { resolve } from '$app/paths';
	import Logo from '#lib/components/Logo.svelte';
	import { Card, CardContent, CardDescription, CardHeader } from '@openpost/ui/components/card';
	import { Skeleton } from '@openpost/ui/components/skeleton';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';
	import { cn } from '#lib/utils.ts';

	interface Props {
		title: string;
		description?: string;
		icon?: Snippet;
		children?: Snippet;
		maxWidth?: 'md' | 'lg';
		logoHref?: string | null;
		loading?: boolean;
		loadingLabel?: string;
		/** On wide screens, says beside the card what the product is. For the ways in. */
		showcase?: boolean;
		/** Where the source code of the running version is offered. The ways in link to it. */
		sourceURL?: string;
		/** The server's answer that brings `sourceURL` is still on its way. */
		sourcePending?: boolean;
		class?: string;
	}

	let {
		title,
		description,
		icon,
		children,
		maxWidth = 'md',
		logoHref = null,
		loading = false,
		loadingLabel = 'Loading',
		showcase = false,
		sourceURL,
		sourcePending = false,
		class: className
	}: Props = $props();

	const widthClass = $derived(maxWidth === 'lg' ? 'max-w-lg' : 'max-w-md');
</script>

<div
	class={showcase ? 'lg:grid lg:min-h-dvh lg:grid-cols-[minmax(0,5fr)_minmax(0,7fr)]' : undefined}
>
	{#if showcase}
		<!-- Someone signing in from a shared link may not know the product; a phone has no room for it. -->
		<aside
			class="relative hidden overflow-hidden bg-primary p-12 text-primary-foreground lg:flex lg:flex-col lg:justify-between xl:p-16"
			data-slot="standalone-showcase"
		>
			<!-- The website's wordmark, reversed for the accent surface: Post in white, CC in a lighter tint. -->
			<p
				class="flex items-center gap-3 text-[1.75rem]/none font-extrabold tracking-[-0.03em]"
				data-slot="standalone-wordmark"
			>
				<svg
					xmlns="http://www.w3.org/2000/svg"
					viewBox="82 126 348 312"
					class="h-10 w-auto shrink-0"
					aria-hidden="true"
				>
					<path
						fill="currentColor"
						d="M145 133h222a56 56 0 0 1 56 56v124a56 56 0 0 1-56 56H198l-59 57a7 7 0 0 1-12-6l11-51a56 56 0 0 1-49-56V189a56 56 0 0 1 56-56z"
					/>
					<path
						fill="none"
						stroke="var(--primary)"
						stroke-width="37"
						stroke-linecap="round"
						stroke-linejoin="round"
						d="M188 256l44 46 92-96"
					/>
				</svg>
				{#if appBranding.profile.display_name === 'PostCC'}
					<span dir="ltr"
						>Post<span class="text-[color-mix(in_oklab,currentColor_72%,var(--primary))]">CC</span
						></span
					>
				{:else}
					<span>{appBranding.profile.display_name}</span>
				{/if}
			</p>
			<div class="relative z-10 max-w-md">
				<!-- A translation may say where its line breaks. -->
				<p class="text-4xl/tight font-bold tracking-tight text-balance whitespace-pre-line">
					{m.auth_showcase_title()}
				</p>
				<ul class="mt-8 space-y-4">
					{#each [m.auth_showcase_fields(), m.auth_showcase_preview(), m.auth_showcase_after()] as point (point)}
						<li class="flex items-start gap-3">
							<ThemeIcon role="check" class="mt-1 size-4 shrink-0" />
							<span>{point}</span>
						</li>
					{/each}
				</ul>
			</div>
			<!-- The mark's speech bubble and check, large and faint. -->
			<svg
				xmlns="http://www.w3.org/2000/svg"
				viewBox="80 120 350 320"
				class="pointer-events-none absolute -end-6 bottom-4 h-56 w-auto text-primary-foreground"
				aria-hidden="true"
			>
				<path
					fill="currentColor"
					fill-opacity="0.1"
					d="M145 133h222a56 56 0 0 1 56 56v124a56 56 0 0 1-56 56H198l-59 57a7 7 0 0 1-12-6l11-51a56 56 0 0 1-49-56V189a56 56 0 0 1 56-56z"
				/>
				<path
					fill="none"
					stroke="currentColor"
					stroke-opacity="0.16"
					stroke-width="36"
					stroke-linecap="round"
					stroke-linejoin="round"
					d="M188 256l44 46 92-96"
				/>
			</svg>
			<span aria-hidden="true"></span>
		</aside>
	{/if}
	<!-- Grid tracks size to their content, so a long localized string could push the
card past the viewport on narrow phones. Keep the single track shrinkable. -->
	<main
		data-slot="standalone-shell"
		class="grid w-full grid-cols-[minmax(0,1fr)] place-items-center px-4 sm:px-6"
		style="min-height: 100dvh; padding-top: max(3rem, calc(env(safe-area-inset-top) + 1.5rem)); padding-bottom: max(3rem, calc(env(safe-area-inset-bottom) + 1.5rem));"
	>
		<div class={cn('flex w-full flex-col items-center gap-6', widthClass, className)}>
			{#if logoHref}
				<a
					href={resolve(logoHref as '/')}
					class="inline-flex size-16 items-center justify-center rounded-md focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:outline-none"
					aria-label={appBranding.profile.display_name}
				>
					<Logo width={64} height={50} decorative />
				</a>
			{:else}
				<div class="flex size-16 items-center justify-center" aria-hidden="true">
					<Logo width={64} height={50} decorative />
				</div>
			{/if}

			<Card class="w-full gap-0 py-0">
				<CardHeader class="gap-2 px-5 pt-6 pb-4 text-center sm:px-6">
					{#if icon}
						<div
							class="mx-auto mb-1 flex size-12 items-center justify-center rounded-lg bg-primary/10 text-primary"
							aria-hidden="true"
						>
							{@render icon()}
						</div>
					{/if}
					<!-- Error pages focus the heading programmatically; it is not a control. -->
					<h1 class="text-lg/6 font-semibold tracking-tight focus:outline-none">{title}</h1>
					{#if description}
						<CardDescription class="mx-auto max-w-[48ch] text-sm/relaxed text-balance">
							{description}
						</CardDescription>
					{/if}
				</CardHeader>

				{#if loading || children}
					<CardContent class="px-5 pb-6 sm:px-6">
						{#if loading}
							<div
								data-slot="standalone-loading"
								class="space-y-3"
								role="status"
								aria-live="polite"
								aria-busy="true"
							>
								<Skeleton class="h-14 w-full rounded-md" />
								<Skeleton class="h-4 w-4/5" />
								<Skeleton class="h-10 w-full rounded-md" />
								<span class="sr-only">{loadingLabel}</span>
							</div>
						{:else}
							{@render children?.()}
						{/if}
					</CardContent>
				{/if}
			</Card>

			{#if !sourceURL && sourcePending}
				<!-- Holds the link's place: the card is centered, so the link would push it up. -->
				<div class="-my-2 h-11" aria-hidden="true"></div>
			{/if}
			{#if sourceURL}
				<a
					href={sourceURL}
					target="_blank"
					rel="noreferrer"
					class="-my-2 inline-flex min-h-11 items-center rounded-sm px-2 text-xs text-muted-foreground underline-offset-4 hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
					data-testid="source-code-link">{m.source_code_link()}</a
				>
			{/if}
		</div>
	</main>
</div>
