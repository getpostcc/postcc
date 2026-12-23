<!--
	An instance administrator's additions to one user's free plan limits. The
	server keeps one adjustment per limit: a new amount replaces it and zero
	removes it.
-->
<script lang="ts">
	import { onDestroy } from 'svelte';
	import { userAllowanceGrantsQueryOptions } from '@openpost/query-catalog';
	import { apiProblem, errorStatus, toUserMessage } from '#lib/errors.ts';
	import type { components } from '#lib/api/types.js';
	import { ProtectedIcon, ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { Button } from '@openpost/ui/components/button';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Input } from '@openpost/ui/components/input';
	import { Label } from '@openpost/ui/components/label';
	import { m } from '#lib/paraglide/messages.js';
	import { client } from '#lib/api/client.ts';
	import { adminQueryAPI } from '#lib/query/admin.ts';
	import { queryClient } from '#lib/query/client.ts';

	type InstanceUser = components['schemas']['InstanceUserResponse'];
	type Grant = components['schemas']['AllowanceGrantResponse'];

	interface Props {
		open: boolean;
		user: InstanceUser | null;
		onOpenChange: (open: boolean) => void;
	}

	interface LimitRow {
		key: string;
		label: string;
		/** Storage limits are entered in GB and stored in bytes. */
		bytes: boolean;
		/** What unexpired starter task rewards add, in the row's unit. */
		fromTasks: number;
		/** The adjustment on record: amount, end date and reason. */
		stored: number;
		storedExpires: string;
		storedNote: string;
		/** The number field's value: empty reads as no addition. */
		amount: number | null;
		expires: string;
	}

	// Plan limits are decimal: 1 GB is 1,000,000,000 bytes.
	const bytesPerGB = 1_000_000_000;

	const limits = [
		{ key: 'publications_monthly', label: m.admin_allowance_posts(), bytes: false },
		{ key: 'social_accounts', label: m.common_accounts(), bytes: false },
		{ key: 'team_members', label: m.settings_members(), bytes: false },
		{ key: 'workspaces', label: m.common_workspaces(), bytes: false },
		{
			key: 'media_bytes_stored',
			label: m.admin_allowance_in_gb({ limit: m.plan_usage_storage() }),
			bytes: true
		},
		{
			key: 'media_bytes_uploaded_monthly',
			label: m.admin_allowance_in_gb({ limit: m.admin_allowance_uploads() }),
			bytes: true
		}
	];

	let { open, user, onOpenChange }: Props = $props();

	let rows = $state<LimitRow[]>([]);
	let note = $state('');
	let loading = $state(false);
	let saving = $state(false);
	let saved = $state(false);
	let error = $state('');
	// The user has not created an organization, so there are no limits to raise.
	let missing = $state(false);
	let requestSequence = 0;

	const paid = $derived((user?.plan_ids ?? []).length > 0);
	const today = $derived(localDate(new Date()));

	function localDate(date: Date): string {
		const month = String(date.getMonth() + 1).padStart(2, '0');
		const day = String(date.getDate()).padStart(2, '0');
		return `${date.getFullYear()}-${month}-${day}`;
	}

	function applyGrants(grants: Grant[]) {
		const now = Date.now();
		const running = grants.filter(
			(grant) => !grant.expires_at || new Date(grant.expires_at).getTime() > now
		);
		rows = limits.map((limit) => {
			const unit = limit.bytes ? bytesPerGB : 1;
			const adjustment = running.find(
				(grant) => grant.source === 'admin' && grant.limit_key === limit.key
			);
			const fromTasks = running
				.filter((grant) => grant.source === 'task' && grant.limit_key === limit.key)
				.reduce((sum, grant) => sum + grant.amount, 0);
			const stored = (adjustment?.amount ?? 0) / unit;
			const storedExpires = adjustment?.expires_at
				? localDate(new Date(adjustment.expires_at))
				: '';
			return {
				...limit,
				fromTasks: fromTasks / unit,
				stored,
				storedExpires,
				storedNote: adjustment?.note ?? '',
				amount: stored,
				expires: storedExpires
			};
		});
	}

	function entered(row: LimitRow): number {
		return row.amount ?? 0;
	}

	function valid(row: LimitRow): boolean {
		const value = entered(row);
		if (!Number.isFinite(value) || value < 0) return false;
		return row.bytes || Number.isInteger(value);
	}

	function changed(row: LimitRow): boolean {
		const value = entered(row);
		if (value !== row.stored) return true;
		return value > 0 && row.expires !== row.storedExpires;
	}

	const canSave = $derived(rows.every(valid) && rows.some(changed));

	const readGrants = (userID: string) =>
		queryClient.fetchQuery(userAllowanceGrantsQueryOptions(adminQueryAPI, userID));

	async function load(target: InstanceUser) {
		const sequence = ++requestSequence;
		loading = true;
		error = '';
		missing = false;
		saved = false;
		note = '';
		rows = [];
		try {
			const data = await readGrants(target.id);
			if (sequence === requestSequence) applyGrants(data.grants ?? []);
		} catch (cause) {
			if (sequence !== requestSequence) return;
			if (errorStatus(cause) === 404) missing = true;
			else error = toUserMessage(cause, m.admin_allowance_load_failed());
		} finally {
			if (sequence === requestSequence) loading = false;
		}
	}

	$effect(() => {
		if (open && user) void load(user);
	});

	function handleOpenChange(isOpen: boolean) {
		if (!isOpen) {
			requestSequence += 1;
			loading = false;
			saving = false;
		}
		onOpenChange(isOpen);
	}

	async function save() {
		if (!user || !canSave) return;
		const target = user;
		const sequence = ++requestSequence;
		saving = true;
		saved = false;
		error = '';
		try {
			for (const row of rows.filter(changed)) {
				const value = entered(row);
				const body: components['schemas']['SetUserAllowanceGrantInputBody'] = {
					amount: row.bytes ? Math.round(value * bytesPerGB) : value
				};
				if (value > 0) {
					const reason = note.trim() || row.storedNote;
					if (reason) body.note = reason;
					// The adjustment counts through the whole of its last day.
					if (row.expires) body.expires_at = new Date(`${row.expires}T23:59:59`).toISOString();
				}
				const result = await client.PUT('/admin/users/{user_id}/allowance-grants/{limit_key}', {
					params: { path: { user_id: target.id, limit_key: row.key } },
					body
				});
				if (result.error) throw apiProblem(result);
			}
			const data = await readGrants(target.id);
			if (sequence !== requestSequence) return;
			applyGrants(data.grants ?? []);
			note = '';
			saved = true;
		} catch (cause) {
			if (sequence === requestSequence)
				error = toUserMessage(cause, m.admin_allowance_save_failed());
		} finally {
			if (sequence === requestSequence) saving = false;
		}
	}

	onDestroy(() => {
		requestSequence += 1;
	});
</script>

<Dialog.Root {open} onOpenChange={handleOpenChange}>
	<Dialog.Content class="sm:max-w-xl" data-testid="allowance-dialog">
		<Dialog.Header>
			<Dialog.Title>
				{m.settings_instance_adjust_allowance_user({
					user: user?.display_name?.trim() || user?.email || ''
				})}
			</Dialog.Title>
			<Dialog.Description>{m.admin_allowance_body()}</Dialog.Description>
		</Dialog.Header>

		<div class="space-y-4">
			{#if missing}
				<InlineNotice tone="info" message={m.admin_allowance_no_organization()} />
			{:else if loading}
				<p class="flex items-center gap-2 text-sm text-muted-foreground">
					<ProtectedIcon icon="loading" class="size-4 animate-spin motion-reduce:animate-none" />
					{m.common_loading()}
				</p>
			{:else if rows.length > 0}
				{#if paid}
					<InlineNotice tone="info" message={m.admin_allowance_paid_plan()} />
				{/if}
				<div>
					<div
						class="hidden grid-cols-[1fr_7rem_10rem] gap-3 pb-1 text-xs text-muted-foreground sm:grid"
						aria-hidden="true"
					>
						<span></span>
						<span>{m.admin_allowance_added()}</span>
						<span>{m.admin_allowance_expires()}</span>
					</div>
					<ul class="divide-y border-y">
						{#each rows as row (row.key)}
							<li
								class="grid grid-cols-2 gap-x-3 gap-y-1.5 py-3 sm:grid-cols-[1fr_7rem_10rem] sm:items-start"
								data-limit={row.key}
							>
								<div class="col-span-2 min-w-0 sm:col-span-1 sm:pt-1.5">
									<Label for={`allowance-${row.key}`}>{row.label}</Label>
									{#if row.fromTasks > 0}
										<p class="mt-0.5 text-xs text-muted-foreground">
											{m.admin_allowance_from_tasks({ amount: row.fromTasks })}
										</p>
									{/if}
									{#if row.storedNote}
										<p class="mt-0.5 text-xs wrap-anywhere text-muted-foreground" dir="auto">
											{m.admin_allowance_reason_shown({ note: row.storedNote })}
										</p>
									{/if}
								</div>
								<div>
									<span
										class="mb-1 block text-xs text-muted-foreground sm:hidden"
										aria-hidden="true"
									>
										{m.admin_allowance_added()}
									</span>
									<Input
										id={`allowance-${row.key}`}
										type="number"
										min="0"
										step={row.bytes ? '0.1' : '1'}
										inputmode={row.bytes ? 'decimal' : 'numeric'}
										aria-invalid={!valid(row)}
										bind:value={row.amount}
										disabled={saving}
									/>
								</div>
								<div>
									<span
										class="mb-1 block text-xs text-muted-foreground sm:hidden"
										aria-hidden="true"
									>
										{m.admin_allowance_expires()}
									</span>
									<Input
										type="date"
										min={today}
										aria-label={`${row.label}: ${m.admin_allowance_expires()}`}
										bind:value={row.expires}
										disabled={saving || !(entered(row) > 0)}
									/>
								</div>
							</li>
						{/each}
					</ul>
				</div>
				<div class="space-y-2">
					<Label for="allowance-note">{m.admin_allowance_note()}</Label>
					<Input id="allowance-note" maxlength={500} bind:value={note} disabled={saving} />
				</div>
			{/if}

			{#if error}
				<InlineNotice tone="error" message={error} />
			{/if}
			{#if saved}
				<p
					class="flex items-center gap-2 text-sm text-emerald-600 dark:text-emerald-400"
					role="status"
				>
					<ThemeIcon role="check" class="size-4" />
					{m.admin_allowance_saved()}
				</p>
			{/if}
		</div>

		<Dialog.Footer class="gap-2 sm:gap-0">
			<Button variant="outline" onclick={() => handleOpenChange(false)} disabled={saving}>
				{m.common_close()}
			</Button>
			{#if !missing}
				<Button onclick={save} disabled={!canSave || saving || loading}>
					{#if saving}
						<ProtectedIcon icon="loading" class="size-4 animate-spin motion-reduce:animate-none" />
					{/if}
					{m.common_save()}
				</Button>
			{/if}
		</Dialog.Footer>
	</Dialog.Content>
</Dialog.Root>
