<!--
	The Workspace's webhooks: addresses that hear when a post is published,
	fails, is scheduled or is cancelled. Admins add, test and delete them here.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import type { WorkspaceWebhook, WorkspaceWebhookDelivery } from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import { Checkbox } from '@openpost/ui/components/checkbox';
	import { Input } from '@openpost/ui/components/input';
	import { Label } from '@openpost/ui/components/label';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import AsyncActionButton from '#lib/components/async-action-button.svelte';
	import DestructiveConfirmDialog from '#lib/components/destructive-confirm-dialog.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import PageLoading from '#lib/components/page-loading.svelte';
	import SectionHeader from '#lib/components/section-header.svelte';
	import { writeClipboardText } from '#lib/clipboard.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { developerDocsURL } from '#lib/product-site.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { readQueryErrorMessage } from '#lib/query/error-message.ts';
	import {
		createWorkspaceWebhook,
		deleteWorkspaceWebhook,
		refreshWebhookDeliveries,
		testWorkspaceWebhook,
		workspaceWebhookDeliveriesQuery,
		workspaceWebhooksQuery
	} from '#lib/query/workspace-webhooks.ts';
	import { showToast } from '#lib/toast.ts';
	import { m } from '#lib/paraglide/messages.js';

	let { workspaceId, workspaceName }: { workspaceId: string; workspaceName: string } = $props();

	const fieldId = $props.id();
	const webhooksQuery = createQuery(
		() => workspaceWebhooksQuery(workspaceId),
		() => queryClient
	);
	const deliveriesQuery = createQuery(
		() => workspaceWebhookDeliveriesQuery(workspaceId),
		() => queryClient
	);
	const webhooks = $derived(webhooksQuery.data?.webhooks ?? []);
	const eventTypes = $derived(webhooksQuery.data?.eventTypes ?? []);
	const limit = $derived(webhooksQuery.data?.limit ?? 0);
	const deliveries = $derived(deliveriesQuery.data ?? []);
	const full = $derived(limit > 0 && webhooks.length >= limit);

	let address = $state('');
	// What most people want to hear about; the others are opt-in.
	let chosen = $state<string[]>(['post.published', 'post.failed']);
	let busy = $state(false);
	let error = $state('');
	let created = $state<{ url: string; secret: string } | null>(null);
	let copyState = $state<'idle' | 'copied' | 'failed'>('idle');
	let testingId = $state('');
	let deleting = $state<WorkspaceWebhook | null>(null);
	let confirmOpen = $state(false);

	// Another Workspace's secret must not stay on screen after a switch.
	$effect(() => {
		void workspaceId;
		created = null;
		error = '';
		address = '';
	});

	const addressValid = $derived(/^https:\/\/[^\s/]+/i.test(address.trim()));
	const canAdd = $derived(addressValid && chosen.length > 0 && !busy && !full);

	function eventLabel(event: string): string {
		switch (event) {
			case 'post.published':
				return m.common_post_published();
			case 'post.failed':
				return m.webhooks_event_failed();
			case 'post.scheduled':
				return m.webhooks_event_scheduled();
			case 'post.cancelled':
				return m.webhooks_event_cancelled();
			case 'ping':
				return m.webhooks_event_ping();
			default:
				return event;
		}
	}

	// Events read in the order the form lists them, whatever order they were saved in.
	function eventSummary(events: string[]): string {
		const order = (event: string) => eventTypes.indexOf(event) + 1 || eventTypes.length + 1;
		return events
			.toSorted((a, b) => order(a) - order(b))
			.map(eventLabel)
			.join(' · ');
	}

	const addressOf = (webhookId: string) =>
		webhooks.find((webhook) => webhook.id === webhookId)?.url ?? '';

	function toggle(event: string) {
		chosen = chosen.includes(event) ? chosen.filter((item) => item !== event) : [...chosen, event];
	}

	function formatDateTime(value: string): string {
		return new Intl.DateTimeFormat(getLocaleTag(), {
			dateStyle: 'medium',
			timeStyle: 'short'
		}).format(new Date(value));
	}

	type DeliveryResult = { label: string; good: boolean };

	function deliveryResult(delivery: WorkspaceWebhookDelivery): DeliveryResult {
		switch (delivery.status) {
			case 'delivered':
				return {
					label: m.webhooks_status_delivered({ status: delivery.response_status }),
					good: true
				};
			case 'failed':
				return {
					label: delivery.response_status
						? m.webhooks_status_failed_http({ status: delivery.response_status })
						: m.webhooks_status_unreachable(),
					good: false
				};
			case 'cancelled':
				return { label: m.webhooks_status_cancelled(), good: false };
			default:
				return { label: m.common_pending(), good: true };
		}
	}

	async function add() {
		if (!canAdd) return;
		busy = true;
		error = '';
		try {
			const result = await createWorkspaceWebhook(workspaceId, address.trim(), chosen);
			created = { url: result.webhook.url, secret: result.signingSecret };
			copyState = 'idle';
			address = '';
		} catch (cause) {
			error = toUserMessage(cause, m.webhooks_save_failed());
		} finally {
			busy = false;
		}
	}

	async function copySecret() {
		if (!created) return;
		try {
			await writeClipboardText(created.secret);
			copyState = 'copied';
		} catch {
			copyState = 'failed';
		}
	}

	async function sendTest(webhook: WorkspaceWebhook) {
		if (testingId) return;
		testingId = webhook.id;
		error = '';
		try {
			await testWorkspaceWebhook(workspaceId, webhook.id);
			showToast(m.webhooks_test_sent(), 'success');
			// The request goes out in the background; look again once it has had time to answer.
			const workspace = workspaceId;
			for (const wait of [2000, 6000])
				setTimeout(() => void refreshWebhookDeliveries(workspace), wait);
		} catch (cause) {
			error = toUserMessage(cause, m.webhooks_test_failed());
		} finally {
			testingId = '';
		}
	}

	async function confirmDelete() {
		const webhook = deleting;
		if (!webhook) return { ok: false };
		try {
			await deleteWorkspaceWebhook(workspaceId, webhook.id);
			if (created?.url === webhook.url) created = null;
			deleting = null;
			return { ok: true };
		} catch (cause) {
			return { ok: false, message: toUserMessage(cause, m.webhooks_delete_failed()) };
		}
	}
</script>

<div class="mt-6 border-t pt-6" data-testid="workspace-webhooks">
	<SectionHeader
		title={m.webhooks_title()}
		description={m.webhooks_description({ workspace: workspaceName })}
		class="mb-2"
	/>
	<a
		href={developerDocsURL('webhooks')}
		target="_blank"
		rel="noreferrer"
		class="mb-4 inline-flex min-h-11 items-center gap-2 text-sm font-medium text-primary hover:underline"
		data-testid="webhook-docs-link"
	>
		{m.webhooks_docs()}
		<ThemeIcon role="external-link" class="size-4" aria-hidden="true" />
	</a>

	{#if webhooksQuery.isError && !webhooksQuery.data}
		<InlineNotice
			tone="error"
			message={readQueryErrorMessage(webhooksQuery.error) ?? m.webhooks_load_failed()}
		>
			{#snippet actions()}
				<Button variant="outline" size="sm" onclick={() => webhooksQuery.refetch()}>
					{m.common_retry()}
				</Button>
			{/snippet}
		</InlineNotice>
	{:else if webhooksQuery.isPending}
		<PageLoading layout="list" label={m.common_loading()} items={2} />
	{:else}
		<form
			class="grid gap-4"
			onsubmit={(event) => {
				event.preventDefault();
				void add();
			}}
		>
			<div class="space-y-2">
				<Label for="{fieldId}-address">{m.templates_address()}</Label>
				<Input
					id="{fieldId}-address"
					bind:value={address}
					type="url"
					inputmode="url"
					dir="ltr"
					autocomplete="off"
					spellcheck={false}
					placeholder="https://example.com/postcc"
					maxlength={2000}
					disabled={busy || full}
					aria-describedby="{fieldId}-address-hint"
				/>
				<p id="{fieldId}-address-hint" class="text-xs text-muted-foreground">
					{full ? m.webhooks_limit_reached({ count: limit }) : m.webhooks_address_hint()}
				</p>
			</div>
			<fieldset class="space-y-2" disabled={busy || full}>
				<legend class="text-sm font-medium">{m.webhooks_events()}</legend>
				<div class="grid gap-2 sm:grid-cols-2">
					{#each eventTypes as event (event)}
						<Label
							class="flex min-h-11 items-center gap-2 rounded-md border px-3 text-sm sm:min-h-9"
						>
							<Checkbox checked={chosen.includes(event)} onCheckedChange={() => toggle(event)} />
							{eventLabel(event)}
						</Label>
					{/each}
				</div>
			</fieldset>
			<div>
				<Button type="submit" disabled={!canAdd} data-testid="webhook-add">
					{m.webhooks_add()}
				</Button>
			</div>
		</form>

		{#if error}<InlineNotice tone="error" message={error} class="mt-4" />{/if}

		{#if created}
			<div
				class="mt-4 rounded-lg border border-amber-300/50 bg-amber-50 p-4 text-sm text-amber-950"
				data-feedback-redact
				data-testid="webhook-secret"
			>
				<p class="font-medium">{m.webhooks_secret_once()}</p>
				<Input
					class="mt-2 font-mono text-xs"
					value={created.secret}
					readonly
					dir="ltr"
					aria-label={m.webhooks_secret_label()}
					onclick={(event) => event.currentTarget.select()}
					onfocus={(event) => event.currentTarget.select()}
				/>
				<AsyncActionButton
					type="button"
					variant="outline"
					class="mt-3 gap-2 border-amber-700/30 bg-white/80 text-amber-950 hover:bg-white"
					state={copyState === 'copied' ? 'success' : copyState === 'failed' ? 'error' : 'idle'}
					label={m.common_copy()}
					successLabel={m.common_copied()}
					errorLabel={m.common_retry()}
					icon="copy"
					announce={false}
					onclick={copySecret}
				/>
				<p class={copyState === 'failed' ? 'mt-2' : 'sr-only'} aria-live="polite">
					{copyState === 'copied'
						? m.webhooks_secret_copied()
						: copyState === 'failed'
							? m.webhooks_secret_copy_failed()
							: ''}
				</p>
			</div>
		{/if}

		{#if webhooks.length === 0}
			<p class="mt-4 rounded-md border bg-muted/20 p-4 text-sm text-muted-foreground">
				{m.webhooks_empty()}
			</p>
		{:else}
			<ul class="mt-4 space-y-2" data-testid="webhook-list">
				{#each webhooks as webhook (webhook.id)}
					<li
						class="flex flex-col gap-3 rounded-md border px-3 py-3 sm:flex-row sm:items-center sm:justify-between"
					>
						<div class="min-w-0">
							<p class="truncate font-mono text-sm" dir="ltr" title={webhook.url}>{webhook.url}</p>
							<p class="mt-1 text-xs text-muted-foreground">
								{eventSummary(webhook.event_types)}
							</p>
						</div>
						<div class="flex shrink-0 items-center gap-2">
							<Button
								variant="outline"
								size="sm"
								disabled={Boolean(testingId)}
								onclick={() => void sendTest(webhook)}
							>
								{m.webhooks_send_test()}
							</Button>
							<Button
								variant="outline"
								size="sm"
								onclick={() => {
									deleting = webhook;
									confirmOpen = true;
								}}
							>
								{m.common_delete()}
							</Button>
						</div>
					</li>
				{/each}
			</ul>

			<div class="mt-6 flex items-center justify-between gap-3">
				<h3 class="text-sm font-semibold">{m.webhooks_recent()}</h3>
				<Button
					variant="outline"
					size="sm"
					disabled={deliveriesQuery.isFetching}
					onclick={() => deliveriesQuery.refetch()}
				>
					{m.common_refresh()}
				</Button>
			</div>
			{#if deliveriesQuery.isError && !deliveriesQuery.data}
				<InlineNotice
					tone="error"
					message={readQueryErrorMessage(deliveriesQuery.error) ?? m.webhooks_load_failed()}
					class="mt-3"
				/>
			{:else if deliveries.length === 0}
				<p class="mt-3 rounded-md border bg-muted/20 p-4 text-sm text-muted-foreground">
					{m.webhooks_no_deliveries()}
				</p>
			{:else}
				<ul class="mt-3 divide-y rounded-md border" data-testid="webhook-deliveries">
					{#each deliveries as delivery (delivery.id)}
						{@const result = deliveryResult(delivery)}
						<li class="flex flex-wrap items-center justify-between gap-x-3 gap-y-1 px-3 py-2.5">
							<div class="min-w-0">
								<p class="text-sm font-medium">{eventLabel(delivery.event_type)}</p>
								<p class="truncate text-xs text-muted-foreground">
									{formatDateTime(delivery.created_at)}
									{#if delivery.attempts > 1}
										· {m.webhooks_attempts({ count: delivery.attempts })}
									{/if}
									{#if webhooks.length > 1}
										· <span dir="ltr">{addressOf(delivery.webhook_id)}</span>
									{/if}
								</p>
							</div>
							<span
								class={[
									'inline-flex w-fit items-center rounded-full border px-2 py-0.5 text-xs font-medium',
									result.good
										? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700'
										: 'border-destructive/30 bg-destructive/10 text-destructive'
								]}
							>
								{result.label}
							</span>
						</li>
					{/each}
				</ul>
			{/if}
		{/if}
	{/if}
</div>

<DestructiveConfirmDialog
	bind:open={confirmOpen}
	title={m.webhooks_delete_title()}
	description={m.webhooks_delete_body({ url: deleting?.url ?? '' })}
	onConfirm={confirmDelete}
/>
