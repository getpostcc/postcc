<!--
	What needs the person before anything else: posts that failed, each with the
	one step that fits its failure, posts whose account came back too late,
	accounts whose authorization ran out, and a month's posts that are about to
	run out.
	The Posts page keeps the full per-account recovery controls.
-->
<script lang="ts">
	import { SvelteMap, SvelteSet } from 'svelte/reactivity';
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { client, type SocialAccount } from '#lib/api/client.ts';
	import type { components } from '#lib/api/types.js';
	import { resolveAppPath } from '#lib/app-path.ts';
	import SocialAccountAvatar from '#lib/components/social-account-avatar.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { failureReason, failureRecovery, platformNames } from '#lib/home/workbench.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { publicationListTitle } from '#lib/publication-title.ts';
	import { formatWaitUntil, reconnectWaitHint } from '#lib/reconnect-wait.ts';
	import { serverText } from '#lib/server-text.svelte.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { showToast } from '#lib/toast.ts';
	import { getPlatformName } from '#lib/utils.ts';
	import PostThumb from '#lib/components/post-thumb.svelte';

	type Publication = components['schemas']['PublicationResponse'];

	let {
		failed,
		late = [],
		reconnect,
		waits,
		allowance,
		workspaceId,
		canEdit
	}: {
		failed: Publication[];
		/** Posts that only go out when somebody decides so. */
		late?: Publication[];
		reconnect: SocialAccount[];
		/** Until when planned posts wait for an account, by account. */
		waits?: Map<string, string>;
		/** The month's posts when they are low or used up. */
		allowance:
			| { left: number; limit: number; renews: string; planHref: string | undefined }
			| undefined;
		workspaceId: string;
		canEdit: boolean;
	} = $props();

	const retrying = new SvelteSet<string>();
	const retryErrors = new SvelteMap<string, string>();

	const postHref = (publication: Publication) =>
		resolveAppPath(`/publications/${encodeURIComponent(publication.id)}`);
	const accountHref = (accountId: string) =>
		resolveAppPath(`/settings?tab=accounts&account_id=${encodeURIComponent(accountId)}`);

	async function retry(
		publication: Publication,
		destinations: { accountId: string; targetKey: string }[]
	) {
		if (retrying.has(publication.id)) return;
		retrying.add(publication.id);
		retryErrors.delete(publication.id);
		try {
			for (const destination of destinations) {
				const { error } = await client.POST('/publications/{id}/renditions/{account_id}/retry', {
					params: {
						path: { id: publication.id, account_id: destination.accountId },
						query: { target_key: destination.targetKey }
					}
				});
				if (error) throw new Error(error.detail || m.activity_delivery_failed());
			}
			showToast(m.home_retry_queued(), 'success');
		} catch (cause) {
			retryErrors.set(publication.id, toUserMessage(cause, m.activity_delivery_failed()));
		} finally {
			retrying.delete(publication.id);
			// Destinations queued before a failure have left the failed list too.
			ui.invalidatePublications(
				{ workspaceId, scopes: ['activity'], activities: ['failed', 'scheduled'] },
				{ immediate: true }
			);
		}
	}
</script>

<section
	class="rounded-xl border border-destructive/40 bg-card p-4 md:p-5"
	aria-labelledby="home-attention-title"
	data-testid="home-attention"
>
	<h2 id="home-attention-title" class="flex items-center gap-2 font-semibold">
		<span class="size-2 rounded-full bg-destructive" aria-hidden="true"></span>
		{m.common_needs_attention()}
	</h2>

	{#if failed.length > 0}
		<div class="mt-3" data-testid="home-failed">
			<div class="flex flex-wrap items-center justify-between gap-2">
				<h3 class="text-sm font-medium text-muted-foreground">{m.home_failed_title()}</h3>
				<Button
					variant="ghost"
					size="sm"
					class="min-h-11 md:min-h-9"
					href={resolveAppPath('/publications?tab=failed')}
				>
					{m.home_failed_all()}
				</Button>
			</div>
			<ul class="divide-y">
				{#each failed as publication (publication.id)}
					{@const reason = failureReason(publication)}
					{@const recovery = failureRecovery(publication)}
					{@const retryError = retryErrors.get(publication.id)}
					<li class="flex flex-wrap items-center gap-x-3 gap-y-2 py-3">
						<PostThumb {publication} />
						<div class="min-w-0 flex-1 basis-40">
							<a
								href={postHref(publication)}
								class="block truncate rounded-sm font-medium hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
								>{publicationListTitle(publication)}</a
							>
							{#if platformNames(publication)}
								<p class="truncate text-xs text-muted-foreground">{platformNames(publication)}</p>
							{/if}
							{#if reason}
								<p class="mt-0.5 text-sm wrap-anywhere text-destructive">{serverText(reason)}</p>
							{/if}
							{#if retryError}
								<p class="mt-0.5 text-sm wrap-anywhere text-destructive" role="alert">
									{retryError}
								</p>
							{/if}
						</div>
						{#if canEdit && recovery.kind === 'retry'}
							<Button
								variant="outline"
								size="sm"
								class="min-h-11 gap-1.5 md:min-h-9"
								disabled={retrying.has(publication.id)}
								onclick={() => retry(publication, recovery.destinations)}
							>
								<ThemeIcon role="refresh" class="size-4" />
								{m.publication_delivery_retry()}
							</Button>
						{:else if canEdit && recovery.kind === 'edit'}
							<Button
								variant="outline"
								size="sm"
								class="min-h-11 md:min-h-9"
								href={resolveAppPath('/publications?tab=failed')}
							>
								{m.home_failed_fix()}
							</Button>
						{:else if canEdit && recovery.kind === 'account'}
							<Button
								variant="outline"
								size="sm"
								class="min-h-11 md:min-h-9"
								href={accountHref(recovery.accountId)}
							>
								{m.publication_delivery_review_destination()}
							</Button>
						{:else}
							<Button
								variant="ghost"
								size="sm"
								class="min-h-11 md:min-h-9"
								href={postHref(publication)}
							>
								{m.common_open_post()}
							</Button>
						{/if}
					</li>
				{/each}
			</ul>
		</div>
	{/if}

	{#if late.length > 0}
		<div class={['mt-3', failed.length > 0 && 'border-t pt-3']} data-testid="home-late">
			<h3 class="text-sm font-medium text-muted-foreground">{m.late_post_home()}</h3>
			<ul class="divide-y">
				{#each late as publication (publication.id)}
					<li class="flex flex-wrap items-center gap-x-3 gap-y-2 py-3">
						<PostThumb {publication} />
						<div class="min-w-0 flex-1 basis-40">
							<p class="truncate font-medium">{publicationListTitle(publication)}</p>
							{#if publication.scheduled_at}
								<p class="text-sm text-muted-foreground">
									{m.late_post_home_planned({ date: formatWaitUntil(publication.scheduled_at) })}
								</p>
							{/if}
						</div>
						<Button
							variant="outline"
							size="sm"
							class="min-h-11 md:min-h-9"
							href={postHref(publication)}
						>
							{canEdit ? m.late_post_decide() : m.common_open_post()}
						</Button>
					</li>
				{/each}
			</ul>
		</div>
	{/if}

	{#if reconnect.length > 0}
		<div
			class={['mt-3', failed.length + late.length > 0 && 'border-t pt-3']}
			data-testid="home-reconnect"
		>
			<h3 class="text-sm font-medium text-muted-foreground">{m.home_reconnect_title()}</h3>
			<ul class="divide-y">
				{#each reconnect as account (account.id)}
					{@const waitUntil = waits?.get(account.id)}
					<li class="flex flex-wrap items-center gap-3 py-3">
						<SocialAccountAvatar
							name={account.account_username}
							platform={account.platform}
							avatarUrl={account.account_avatar_url}
							size="sm"
						/>
						<div class="min-w-0 flex-1">
							<p class="truncate">
								<bdi>{account.account_username}</bdi>
								<span class="text-muted-foreground"> · {getPlatformName(account.platform)}</span>
							</p>
							{#if waitUntil}
								<p class="text-sm text-muted-foreground" data-testid="home-reconnect-wait">
									{reconnectWaitHint(waitUntil)}
								</p>
							{/if}
						</div>
						<Button
							variant="outline"
							size="sm"
							class="min-h-11 md:min-h-9"
							href={accountHref(account.id)}
						>
							{m.video_editor_gate_reconnect_cta()}
						</Button>
					</li>
				{/each}
			</ul>
		</div>
	{/if}

	{#if allowance}
		<div
			class={[
				'mt-3 flex flex-wrap items-center gap-x-3 gap-y-2',
				failed.length + late.length + reconnect.length > 0 && 'border-t pt-3'
			]}
			data-testid="home-attention-allowance"
		>
			<div class="min-w-0 flex-1 basis-40">
				<h3 class="font-medium">
					{allowance.left > 0
						? m.home_attention_allowance_low({ left: allowance.left, limit: allowance.limit })
						: m.home_allowance_none()}
				</h3>
				<p class="text-sm text-muted-foreground">
					{m.home_allowance_renews({ date: allowance.renews })}
				</p>
			</div>
			{#if allowance.planHref}
				<Button
					variant="outline"
					size="sm"
					class="min-h-11 md:min-h-9"
					href={resolveAppPath(allowance.planHref)}
				>
					{m.settings_plan()}
				</Button>
			{/if}
		</div>
	{/if}
</section>
