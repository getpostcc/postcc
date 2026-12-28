<!--
	The post that waits for a plan: its picture, its title and what happens to
	it once the payment method is confirmed. It is there so that nobody has to
	wonder whether choosing a plan loses the post.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import { publicationDetailQueryOptions } from '@openpost/query-catalog';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import PlatformIcon from '#lib/components/platform-icon.svelte';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { mediaThumbnailURL } from '#lib/media-thumbnail.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { publicationPreviewMedia, publicationPreviewText } from '#lib/publication-preview.ts';
	import { queryAPI } from '#lib/query/api.ts';
	import { getPlatformColor } from '#lib/utils.ts';
	import { planDialog } from './plan-dialog-state.svelte.ts';

	let { workspaceId, compact = false }: { workspaceId: string; compact?: boolean } = $props();

	const sending = $derived(planDialog.sending);
	const publicationId = $derived(sending?.publicationId ?? '');
	const publicationQuery = createQuery(() => ({
		...publicationDetailQueryOptions(queryAPI, workspaceId, publicationId),
		enabled: Boolean(publicationId && workspaceId)
	}));
	const publication = $derived(publicationQuery.data);
	const media = $derived(publication ? publicationPreviewMedia(publication) : undefined);
	const platforms = $derived([
		...new Set((publication?.renditions ?? []).map((rendition) => rendition.platform))
	]);
	const time = $derived(
		publication?.scheduled_at
			? new Intl.DateTimeFormat(getLocaleTag(), {
					month: 'long',
					day: 'numeric',
					hour: '2-digit',
					minute: '2-digit'
				}).format(new Date(publication.scheduled_at))
			: ''
	);
	const promise = $derived.by(() => {
		if (sending?.kind === 'reply') {
			return compact ? m.plan_pay_then_replies() : m.plan_pick_send_reply();
		}
		if (sending?.kind !== 'schedule') {
			return compact ? m.plan_pay_then_sends() : m.plan_pick_send_now();
		}
		if (compact) return m.plan_pay_then_queues();
		return planDialog.byPostingPlan || !time
			? m.plan_pick_send_queue()
			: m.plan_pick_send_at({ time });
	});
</script>

{#if sending}
	<div
		class={[
			'flex min-w-0 items-center gap-3 rounded-xl text-start',
			compact ? 'bg-card p-2.5' : 'bg-primary/8 p-2.5 sm:p-3'
		]}
		data-testid="plan-waiting"
	>
		{#if media}
			<img
				src={mediaThumbnailURL(media)}
				alt=""
				class="size-12 shrink-0 rounded-lg object-cover sm:size-14"
			/>
		{:else}
			<span
				class="grid size-12 shrink-0 place-items-center rounded-lg bg-primary/12 text-primary sm:size-14"
				aria-hidden="true"
			>
				<ThemeIcon role="send" class="size-5" />
			</span>
		{/if}
		<div class="min-w-0 flex-1">
			<p class="text-sm font-semibold text-pretty sm:text-base">{promise}</p>
			{#if publication}
				<p class="truncate text-[13px] text-muted-foreground sm:text-sm">
					{publication.title || publicationPreviewText(publication)}
				</p>
			{/if}
		</div>
		{#if !compact && platforms.length > 0}
			<div class="hidden shrink-0 items-center gap-1.5 sm:flex" aria-hidden="true">
				{#each platforms.slice(0, 4) as platform (platform)}
					{#if platform === 'youtube'}
						<!-- YouTube's mark has to be larger and lead to YouTube, so it is named here. -->
						<span class="text-sm font-semibold">YouTube</span>
					{:else}
						<span
							class={['grid size-8 place-items-center rounded-full', getPlatformColor(platform)]}
						>
							<PlatformIcon {platform} class="size-4 text-white" />
						</span>
					{/if}
				{/each}
			</div>
		{/if}
	</div>
{/if}
