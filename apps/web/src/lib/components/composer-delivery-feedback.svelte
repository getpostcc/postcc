<script lang="ts">
	import type { components } from '#lib/api/types.js';
	import { Button } from '@openpost/ui/components/button';
	import { m } from '#lib/paraglide/messages.js';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { celebratePublished } from '#lib/celebrate-published.ts';
	import {
		deliveryOutcomeBucket,
		deliveryOutcomeSummary,
		deliveryState
	} from '#lib/delivery-outcome.ts';
	import { getPlatformName } from '#lib/utils.ts';
	import InlineNotice from './inline-notice.svelte';
	import DestinationNoticeList from './destination-notice-list.svelte';
	import type { DestinationNotice } from './compose/setting-rules';
	import PublicationDeliveryCard from './publication-delivery-card.svelte';

	type Outcome = components['schemas']['RenditionActionOutcome'];
	type Rendition = Outcome & Partial<components['schemas']['RenditionResponse']>;

	let {
		publicationID,
		renditions,
		notices = [],
		accountLabels = {},
		accountAvatars = {},
		workspaceActivated = false,
		scheduledFor = '',
		retryingRenditionID = '',
		onRetry,
		onManualResolution,
		onCreateAnother
	}: {
		publicationID: string;
		renditions: Rendition[];
		/** Provider notices for the destinations that were just published. */
		notices?: DestinationNotice[];
		accountLabels?: Record<string, string>;
		accountAvatars?: Record<string, string | null | undefined>;
		workspaceActivated?: boolean;
		/** When the post goes out, for one that was scheduled rather than sent. */
		scheduledFor?: string;
		retryingRenditionID?: string;
		onRetry: (renditionID: string) => void | Promise<void>;
		onManualResolution: (renditionID: string) => void | Promise<void>;
		onCreateAnother: () => void | Promise<void>;
	} = $props();

	const summary = $derived(deliveryOutcomeSummary(renditions));
	const allOut = $derived(renditions.length > 0 && summary.succeeded === renditions.length);
	const allPending = $derived(renditions.length > 0 && summary.pending === renditions.length);
	// A post sent at once waits as "scheduled" for the second or two until its job starts.
	const shown = $derived(
		renditions.map((rendition) =>
			!scheduledFor && deliveryState(rendition) === 'scheduled'
				? { ...rendition, status: 'publishing', delivery: undefined }
				: rendition
		)
	);
	const notOut = $derived(
		renditions
			.filter((rendition) => deliveryOutcomeBucket(rendition) === 'failed')
			.map(
				(rendition) =>
					`${accountLabels[rendition.social_account_id] || rendition.account?.display_name || ''} (${getPlatformName(rendition.platform)})`
			)
	);
	// The video is in the TikTok inbox: it arrived, and the last step is the person's.
	const finishThere = $derived(
		renditions.length > 0 &&
			renditions.every((rendition) => deliveryState(rendition) === 'awaiting_user')
	);
	// The counts matter once accounts end differently; until then one sentence says it.
	const progress = $derived(
		allOut
			? m.composer_delivery_all_out()
			: finishThere
				? m.publication_delivery_awaiting_user()
				: allPending
					? m.composer_delivery_all_pending()
					: renditions.length > 1
						? summary.pending === 0 && notOut.length > 0
							? m.composer_delivery_some_failed({ accounts: notOut.join(', ') })
							: m.composer_delivery_summary(summary)
						: summary.failed > 0
							? m.composer_delivery_one_failed()
							: m.composer_delivery_one_unsure()
	);

	// Confetti marks the moment the post is out on every account, once for each post. One that is
	// planned for later has nothing to celebrate yet, and neither has one that partly failed.
	let celebrated = false;
	$effect(() => {
		if (celebrated || scheduledFor || !allOut) return;
		celebrated = true;
		void celebratePublished();
	});

	// The button that was pressed is gone or far below: take the reader to the results.
	function focusResults(heading: HTMLElement) {
		heading.focus();
	}
</script>

<section
	class="mx-auto w-full max-w-2xl px-3 py-4 md:px-6 md:py-6"
	aria-labelledby="composer-delivery-outcomes-heading"
	data-testid="composer-delivery-feedback"
>
	<div class="space-y-4">
		{#if workspaceActivated}
			<InlineNotice
				tone="success"
				message={allOut ? m.workspace_activation_published() : m.workspace_activation_heading()}
			>
				{#if !allOut}
					<p class="mt-0.5">{m.workspace_activation_description()}</p>
				{/if}
			</InlineNotice>
		{/if}
		<div class="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
			<div>
				<h2
					id="composer-delivery-outcomes-heading"
					class="font-semibold outline-none"
					tabindex="-1"
					{@attach focusResults}
				>
					{scheduledFor
						? m.composer_delivery_scheduled({ time: scheduledFor })
						: m.composer_delivery_outcomes()}
				</h2>
				<p class="mt-1 text-sm text-muted-foreground" role="status" aria-live="polite">
					{scheduledFor ? m.composer_delivery_scheduled_hint() : progress}
				</p>
				<DestinationNoticeList {notices} {accountLabels} class="mt-1" />
			</div>
			<div class="flex flex-wrap gap-2 sm:shrink-0">
				<Button
					variant="outline"
					href={resolveAppPath(`/publications/${encodeURIComponent(publicationID)}`)}
				>
					{m.workspace_activation_view_publication()}
				</Button>
				<Button onclick={onCreateAnother}>{m.workspace_activation_create_another()}</Button>
			</div>
		</div>

		<div class="grid gap-3">
			{#each shown as rendition (rendition.id)}
				<PublicationDeliveryCard
					{rendition}
					destinationLabel={accountLabels[rendition.social_account_id]}
					accountAvatarUrl={accountAvatars[rendition.social_account_id] ?? ''}
					retrying={retryingRenditionID === rendition.id}
					{onRetry}
					{onManualResolution}
				/>
			{/each}
		</div>
	</div>
</section>
