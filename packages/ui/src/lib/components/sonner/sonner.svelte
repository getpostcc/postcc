<script lang="ts">
	import { Toaster as Sonner, type ToasterProps as SonnerProps } from 'svelte-sonner';
	import { mode } from 'mode-watcher';
	import { ProtectedIcon, ThemeIcon } from '../../themes/icons/index.js';

	let { ...restProps }: SonnerProps = $props();
</script>

<Sonner
	data-slot="toaster"
	theme={mode.current}
	class="toaster group"
	offset={{ bottom: 'calc(var(--toast-bottom-clearance, 0px) + 24px)' }}
	mobileOffset={{
		top: 'calc(env(safe-area-inset-top, 0px) + 4rem)',
		bottom: 'calc(var(--toast-bottom-clearance, 0px) + 16px)'
	}}
	style="--normal-bg: var(--popover); --normal-text: var(--popover-foreground); --normal-border: var(--border);"
	{...restProps}
>
	{#snippet loadingIcon()}<ProtectedIcon icon="loading" class="size-4 animate-spin motion-reduce:animate-none" />{/snippet}
	{#snippet successIcon()}<ProtectedIcon icon="success" class="size-4" />{/snippet}
	{#snippet errorIcon()}<ProtectedIcon icon="error" class="size-4" />{/snippet}
	{#snippet infoIcon()}<ProtectedIcon icon="info" class="size-4" />{/snippet}
	{#snippet warningIcon()}<ProtectedIcon icon="warning" class="size-4" />{/snippet}
</Sonner>

<style>
	:global([data-sonner-toaster][data-sonner-theme='light']),
	:global([data-sonner-toaster][data-sonner-theme='dark']) {
		--success-text: var(--success-foreground);
		--error-bg:
			linear-gradient(var(--action-destructive), var(--action-destructive)), var(--popover);
		--error-text: var(--action-destructive-foreground);
		--error-border: color-mix(in oklch, var(--destructive) 40%, var(--border));
	}

	@media (max-width: 600px) {
		:global([data-sonner-toaster][data-x-position]) {
			left: var(--mobile-offset-left);
			right: var(--mobile-offset-right);
			width: auto;
			transform: none !important;
			transition: none;
		}

		:global([data-sonner-toaster]) :global([data-sonner-toast]) {
			width: 100%;
		}

		/* A phone has no room outside the toast, so the close button sits inside, at its end. */
		:global([data-sonner-toaster]) :global([data-sonner-toast][data-styled='true']:has([data-close-button])) {
			padding-inline-end: 3rem;
		}

		:global([data-sonner-toaster]) :global([data-sonner-toast][data-styled='true'] [data-close-button]) {
			inset: 50% 0.25rem auto auto;
			border-color: transparent;
			background: transparent;
			transform: translateY(-50%);
		}

		:global([data-sonner-toaster][dir='rtl']) :global([data-sonner-toast][data-styled='true'] [data-close-button]) {
			inset: 50% auto auto 0.25rem;
		}
	}
</style>
