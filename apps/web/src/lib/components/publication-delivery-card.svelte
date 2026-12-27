<script lang="ts">
	import MissingExtras from '#lib/components/missing-extras.svelte';
	import ReconnectWait from '#lib/components/reconnect-wait.svelte';
	import SocialAccountAvatar from '#lib/components/social-account-avatar.svelte';
	import type { components } from '#lib/api/types.js';
	import { Badge } from '@openpost/ui/components/badge';
	import { Button } from '@openpost/ui/components/button';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { serverText } from '#lib/server-text.svelte.ts';
	import { getPlatformName } from '#lib/utils.ts';
	import { deliveryRecoveryAction, deliveryStateLabel } from '#lib/delivery-presentation.ts';
	import { deliveryIsSendingAgain, deliveryState } from '#lib/delivery-outcome.ts';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';

	type ApiRendition = components['schemas']['RenditionResponse'];
	type Rendition = Pick<
		ApiRendition,
		'id' | 'platform' | 'target_key' | 'status' | 'external_url' | 'delivery' | 'account'
	> &
		Partial<
			Pick<
				ApiRendition,
				| 'error_message'
				| 'error_action'
				| 'error_retryable'
				| 'missing_extras'
				| 'reconnect_wait_until'
				| 'late_answer_until'
			>
		>;

	let {
		rendition,
		destinationLabel,
		accountAvatarUrl = '',
		variant = 'card',
		retrying = false,
		errorMessage = '',
		onRetry,
		onEdit,
		onManualResolution
	}: {
		rendition: Rendition;
		destinationLabel?: string;
		accountAvatarUrl?: string | null;
		variant?: 'card' | 'compact';
		retrying?: boolean;
		/** Overrides the human failure reason when the caller has a better one. */
		errorMessage?: string;
		/** Sends a failed post again, or adds what a published one is missing. */
		onRetry?: (renditionID: string) => void | Promise<void>;
		/** Opens the post for editing. Offered instead of Retry when retrying cannot succeed. */
		onEdit?: (renditionID: string) => void | Promise<void>;
		onManualResolution?: (renditionID: string) => void | Promise<void>;
	} = $props();

	const delivery = $derived(rendition.delivery);
	const externalURL = $derived(delivery?.external_url || rendition.external_url);
	const presentedState = $derived(deliveryState(rendition));
	const reconcileHint = $derived.by(() => {
		if (presentedState === 'processing') return m.publication_delivery_processing_hint();
		if (presentedState === 'awaiting_user') return m.publication_delivery_awaiting_user_hint();
		return m.publication_delivery_reconcile();
	});
	const recoveryAction = $derived(
		deliveryRecoveryAction(delivery, rendition.status, rendition.error_action)
	);
	// Validation-style failures cannot succeed on retry; the post needs an edit first.
	const needsEdit = $derived(
		rendition.error_action === 'edit' || delivery?.error_kind === 'validation'
	);
	// Prefer the canonical server-projected destination identity; the explicit
	// avatar prop remains only as a fallback for callers whose rendition type
	// carries no projection (action outcomes) or cached pages read before it.
	const projectedPlatform = $derived(rendition.account?.platform || rendition.platform);
	const platformName = $derived(getPlatformName(projectedPlatform));
	const projectedName = $derived(
		destinationLabel || rendition.account?.display_name || platformName
	);
	// "mastodon:https://mastodon.social" only repeats the server the account is on.
	const target = $derived(
		rendition.target_key &&
			rendition.target_key !== rendition.platform &&
			!rendition.target_key.startsWith(`${rendition.platform}:http`)
			? rendition.target_key
			: ''
	);
	const projectedAvatarUrl = $derived(rendition.account?.avatar_url || accountAvatarUrl || '');
	const failed = $derived(['failed', 'rejected', 'manual_resolution'].includes(presentedState));
	const needsReconnect = $derived(failed && rendition.error_action === 'reconnect');
	// The human reason leads; engine codes stay in the diagnostic report.
	const reason = $derived(
		failed
			? errorMessage ||
					serverText(rendition.error_message ?? '') ||
					serverText(delivery?.terminal_reason ?? '') ||
					m.activity_unknown_failure()
			: ''
	);
	const waitState = $derived.by(() => {
		if (rendition.reconnect_wait_until) return m.reconnect_wait_state();
		return rendition.late_answer_until ? m.late_post_state() : '';
	});
	const tone = $derived.by(() => {
		if (waitState) return 'warning' as const;
		if (['live', 'published', 'success'].includes(presentedState)) return 'success' as const;
		if (failed) return 'destructive' as const;
		if (['queued', 'submitted', 'processing', 'awaiting_user'].includes(presentedState)) {
			return 'info' as const;
		}
		return 'neutral' as const;
	});

	function formatAttempt(value: string) {
		return new Intl.DateTimeFormat(getLocaleTag(), {
			dateStyle: 'medium',
			timeStyle: 'short'
		}).format(new Date(value));
	}
</script>

<article
	class={[
		'flex min-w-0 flex-wrap items-start gap-3',
		variant === 'card' ? 'rounded-xl border bg-card p-4' : 'py-3'
	]}
>
	<SocialAccountAvatar
		name={projectedName}
		platform={projectedPlatform}
		avatarUrl={projectedAvatarUrl}
		size="sm"
		class="mt-0.5 shrink-0"
	/>
	<div class="min-w-0 flex-1">
		<div class="flex flex-wrap items-center gap-x-2 gap-y-1">
			<p class="min-w-0 truncate font-medium">{projectedName}</p>
			<span class="text-xs text-muted-foreground">{platformName}</span>
			<Badge {tone} class="shrink-0">{waitState || deliveryStateLabel(presentedState)}</Badge>
		</div>
		{#if reason}
			<p class="mt-1.5 text-sm text-destructive">{reason}</p>
		{/if}
		{#if target}
			<p class="mt-1 font-mono text-xs break-all text-muted-foreground">
				{m.publication_delivery_target({ target })}
			</p>
		{/if}
		{#if delivery?.last_reconciled_at}
			<p class="mt-1 text-xs text-muted-foreground">
				{m.publication_delivery_reconciled({ date: formatAttempt(delivery.last_reconciled_at) })}
			</p>
		{:else if delivery?.next_reconciliation_at}
			<p class="mt-1 text-xs text-muted-foreground">
				{m.publication_delivery_reconciliation_due({
					date: formatAttempt(delivery.next_reconciliation_at)
				})}
			</p>
		{/if}
		{#if onEdit && needsEdit && (recoveryAction === 'retry' || (failed && recoveryAction === 'none'))}
			<Button class="mt-3" size="sm" onclick={() => onEdit?.(rendition.id)}>
				{m.publication_delivery_edit_retry()}
			</Button>
		{:else if recoveryAction === 'retry' && onRetry}
			<div class="mt-3 flex flex-wrap gap-2">
				{#if needsReconnect && onManualResolution}
					<Button size="sm" onclick={() => onManualResolution(rendition.id)}>
						{m.common_reconnect_account()}
					</Button>
				{/if}
				<Button
					variant={needsReconnect && onManualResolution ? 'outline' : 'default'}
					size="sm"
					disabled={retrying}
					onclick={() => onRetry?.(rendition.id)}
				>
					{retrying ? m.common_loading() : m.publication_delivery_retry()}
				</Button>
			</div>
		{:else if presentedState === 'ambiguous' && recoveryAction === 'none'}
			<p class="mt-2 text-sm text-muted-foreground">
				{deliveryIsSendingAgain(rendition)
					? m.publication_delivery_sending_again({ platform: platformName })
					: m.publication_delivery_check_platform({ platform: platformName })}
			</p>
		{:else if recoveryAction === 'reconcile'}
			<p class="mt-2 text-sm text-muted-foreground">{reconcileHint}</p>
		{:else if recoveryAction === 'manual_resolution'}
			<p class="mt-2 text-sm text-muted-foreground">
				{m.publication_delivery_manual_resolution_help()}
			</p>
			{#if onManualResolution}
				<Button
					class="mt-3"
					variant="outline"
					size="sm"
					onclick={() => onManualResolution(rendition.id)}
				>
					{m.publication_delivery_review_destination()}
				</Button>
			{/if}
		{/if}
	</div>
	{#if externalURL}
		<Button
			href={externalURL}
			target="_blank"
			rel="noreferrer"
			variant="ghost"
			size="sm"
			class="shrink-0 text-muted-foreground"
		>
			{m.publication_view_on_platform({ platform: platformName })}
			<ThemeIcon role="external-link" class="ms-1.5 size-3.5" />
		</Button>
	{/if}
	{#if rendition.reconnect_wait_until}
		<div class="basis-full sm:ps-9">
			<ReconnectWait
				until={rendition.reconnect_wait_until}
				onReconnect={onManualResolution && (() => onManualResolution(rendition.id))}
			/>
		</div>
	{/if}
	{#if rendition.missing_extras?.length}
		<!-- A row of its own: beside the link it would be a narrow strip on a phone. -->
		<div class="basis-full sm:ps-9">
			<MissingExtras
				missing={rendition.missing_extras}
				{platformName}
				adding={retrying}
				onAdd={onRetry && (() => onRetry(rendition.id))}
				onReconnect={onManualResolution && (() => onManualResolution(rendition.id))}
			/>
		</div>
	{/if}
</article>
