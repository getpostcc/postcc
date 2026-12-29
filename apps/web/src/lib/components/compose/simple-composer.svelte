<!--
	The simple publish page: the form on the left (where the post goes, media,
	title and text, each platform's settings, when to post), its preview on the
	right and the publish button at the bottom.

	Tabs under the accounts pick what the form and the preview show: All holds
	the shared media, title and text; a platform's tab holds that account's
	title, its own text when it has one, and its settings. A problem is written
	beside the control that fixes it.

	It is a layout only. `compose-text-post.svelte` owns the draft, saving,
	validation and delivery, and passes its editors in as snippets, so this page
	and the full editor always read and write the same post.
-->
<script lang="ts">
	import { tick, type Snippet } from 'svelte';
	import { MediaQuery } from 'svelte/reactivity';
	import type { SocialAccount } from '#lib/api/client.ts';
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import * as RadioGroup from '@openpost/ui/components/radio-group';
	import * as Select from '@openpost/ui/components/select';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { Tabs, TabsList, TabsTrigger } from '@openpost/ui/components/tabs';
	import { ProtectedIcon, ThemeIcon } from '@openpost/ui/themes/icons/index';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import SocialAccountAvatar from '#lib/components/social-account-avatar.svelte';
	import { destinationPlatformName } from '#lib/components/account-presentation.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { previewColumnQuery } from '#lib/composer/preview-column.ts';
	import { settingLabel } from '#lib/setting-label.ts';
	import type { SettingDefinition } from './composer-host';
	import { issuesAt, type PlacedSimpleIssue } from './simple-issues';
	import type { ComposerIssue } from './validation';

	export interface SimpleTitleField {
		account: SocialAccount;
		definition: SettingDefinition;
		value: string;
	}

	type DeliveryMode = 'now' | 'schedule' | 'queue';

	interface Props {
		/** Delivery results and the first-post celebration, shown above the form. */
		feedback: Snippet;
		/** The post was handed over: its results take the place of the form. */
		delivered?: boolean;
		error: string;
		onDismissError: () => void;

		media: Snippet;
		mediaCount: number;
		addMediaBlockedReason: string;
		/** What the upload under way, or one that failed, says; empty without any. */
		uploadNote: string;
		/** Files chosen on this device or dropped onto the media section. They upload in place. */
		onAddFiles: (files: File[]) => void;
		/** Opens the media library, which also holds stock pictures and the editors. */
		onOpenLibrary: () => void;

		accounts: SocialAccount[];
		selectedAccounts: SocialAccount[];
		accountsLoading: boolean;
		accountLoadError: string;
		canConnect: boolean;
		accountLabel: (account: SocialAccount) => string;
		/** Problems per account id, shown on the account's settings block. */
		accountIssues: Record<string, string[]>;
		accountRecoveryHref: (account: SocialAccount) => string | undefined;
		onToggleAccount: (accountId: string) => void;
		/** Selects every account the plan covers. */
		onSelectAllAccounts: () => void;
		onClearAccounts: () => void;
		onConnect: () => void;
		/**
		 * Set while the Workspace has no account: the platforms the post can be
		 * tried on before connecting, with the ones the author marked. `closed`
		 * says why one cannot be connected yet.
		 */
		trialPlatforms?: { key: string; name: string; selected: boolean; closed: string }[];
		onToggleTrialPlatform: (platform: string) => void;

		titleFields: SimpleTitleField[];
		onTitleChange: (account: SocialAccount, key: string, value: string) => void;
		/** The open tab: an account's id, or null for All. */
		activeAccountId: string | null;
		onSelectTab: (accountId: string | null) => void;
		/** The text editor of the open tab. Its argument keeps it read-only. */
		text: Snippet<[boolean]>;
		textLabel: string;
		/** Accounts whose text differs from the shared one. */
		ownTextAccountIds: ReadonlySet<string>;
		/** Accounts whose media differs from the shared one; that is edited in the full editor. */
		ownMediaAccountIds: ReadonlySet<string>;
		onResetText: (account: SocialAccount) => void;

		platformSettings: Snippet<[SocialAccount]>;
		postingAs: (account: SocialAccount) => string;
		onMoreSettings: (account: SocialAccount) => void;

		/** False while editing a post that is already scheduled; it keeps its own actions. */
		draft: boolean;
		editActions: Snippet;
		/** The buttons wait: the post is on its way out or a time is being found. */
		busy: boolean;
		/** The post is on its way out: its fields are locked. A background save leaves them open. */
		submitting: boolean;
		canPublishNow: boolean;
		publishBlockedReason: string;
		canSchedule: boolean;
		scheduleBlockedReason: string;
		/** The time already picked, or empty. */
		scheduleLabel: string;
		/** The chosen posting plan's next free time when it is known. */
		queueSlot: string;
		/** Whether a zone stands beside those times, because this device's clock reads differently. */
		timesNameZone: boolean;
		plans: { id: string; name: string }[];
		planId: string;
		onPlanChange: (id: string) => void;
		/** Every account's time, when the plan puts them at different times. */
		planAccountTimes: { account: string; time: string }[];
		/** The plan has no times yet, so the usual times are used. */
		planCustomary: boolean;
		/** The plan's next time in the target market, or empty. */
		planTarget: string;
		/** Upcoming times to pick with one press; own marks those from the accounts' results. */
		recommendedTimes: {
			at: string;
			label: string;
			own: boolean;
			target: string;
			selected: boolean;
		}[];
		onPickTime: (at: string) => void;
		onModeChange: (mode: DeliveryMode) => void;
		/** The picked time in the target market, or empty. */
		scheduleTarget: string;
		notices: Snippet;
		saveIndicator: Snippet;
		onPublishNow: () => void;
		onSchedule: () => void;
		onChooseTime: () => void;
		onQueue: () => void;
		onSaveDraft: () => void;
		onDelete?: (event: MouseEvent) => void;

		preview?: Snippet;
		onPreview: () => void;
		/** Every problem with the post, each with the place on the page that fixes it. */
		issues: PlacedSimpleIssue[];
		/** There is content and at least one account to check it against. */
		started: boolean;
		/**
		 * Goes to the text field. Set while there is media and nothing is written: the field may be
		 * out of sight, and no text can be added once the post is out.
		 */
		onWriteText?: () => void;
		/** Whether the post has a video, a picture or text yet. */
		hasContent: boolean;
		/** The checks have an answer for what is on the page now. */
		checked: boolean;
		onIssue: (issue: ComposerIssue) => void;

		onOpenFullEditor: (account?: SocialAccount) => void;
	}

	let {
		feedback,
		delivered = false,
		error,
		onDismissError,
		media,
		mediaCount,
		addMediaBlockedReason,
		uploadNote,
		onAddFiles,
		onOpenLibrary,
		accounts,
		selectedAccounts,
		accountsLoading,
		accountLoadError,
		canConnect,
		accountLabel,
		accountIssues,
		accountRecoveryHref,
		onToggleAccount,
		onSelectAllAccounts,
		onClearAccounts,
		onConnect,
		trialPlatforms,
		onToggleTrialPlatform,
		titleFields,
		onTitleChange,
		activeAccountId,
		onSelectTab,
		text,
		textLabel,
		ownTextAccountIds,
		ownMediaAccountIds,
		onResetText,
		platformSettings,
		postingAs,
		onMoreSettings,
		draft,
		editActions,
		busy,
		submitting,
		canPublishNow,
		publishBlockedReason,
		canSchedule,
		scheduleBlockedReason,
		scheduleLabel,
		queueSlot,
		timesNameZone,
		plans,
		planId,
		onPlanChange,
		planAccountTimes,
		planCustomary,
		planTarget,
		recommendedTimes,
		onPickTime,
		onModeChange,
		scheduleTarget,
		notices,
		saveIndicator,
		onPublishNow,
		onSchedule,
		onChooseTime,
		onQueue,
		onSaveDraft,
		onDelete,
		preview,
		onPreview,
		issues,
		started,
		onWriteText,
		hasContent,
		checked,
		onIssue,
		onOpenFullEditor
	}: Props = $props();

	// Links on this page are ink with an underline: the accent colour is kept for the
	// publish button and for what is selected.
	// The preview sits beside the form when there is room for a second column.
	const sideColumn = new MediaQuery(previewColumnQuery);

	// Only a mouse can drag files onto the page, so only then does the page speak of it.
	const finePointer = new MediaQuery('(pointer: fine)', true);
	let fileInput = $state<HTMLInputElement | null>(null);

	// One press opens the device's own chooser; the page asks nothing in between.
	function chooseFiles() {
		fileInput?.click();
	}

	function addChosenFiles() {
		onAddFiles(Array.from(fileInput?.files ?? []));
		// The same file can be chosen again after it was taken off the post.
		if (fileInput) fileInput.value = '';
	}

	function addDroppedFiles(event: DragEvent) {
		event.preventDefault();
		if (!addMediaBlockedReason) onAddFiles(Array.from(event.dataTransfer?.files ?? []));
	}

	const selectedIds = $derived(new Set(selectedAccounts.map((account) => account.id)));
	// An account the plan paused cannot be posted to, so "Select all" leaves it out.
	const coveredAccounts = $derived(accounts.filter((account) => !account.paused_by_plan));
	const allSelected = $derived(
		coveredAccounts.length > 0 && coveredAccounts.every((account) => selectedIds.has(account.id))
	);

	const tabAccount = $derived(
		selectedAccounts.find((account) => account.id === activeAccountId) ?? null
	);
	const tabId = $derived(tabAccount?.id ?? null);
	// Two accounts on one platform are told apart by their names.
	const tabLabels = $derived.by(() => {
		const counts = new Map<string, number>();
		for (const account of selectedAccounts) {
			const platform = destinationPlatformName(account);
			counts.set(platform, (counts.get(platform) ?? 0) + 1);
		}
		return new Map(
			selectedAccounts.map((account) => {
				const platform = destinationPlatformName(account);
				return [
					account.id,
					(counts.get(platform) ?? 0) > 1 ? `${platform} · ${accountLabel(account)}` : platform
				];
			})
		);
	});
	const shownAccounts = $derived(tabAccount ? [tabAccount] : selectedAccounts);
	const shownTitleFields = $derived(
		tabAccount ? titleFields.filter((field) => field.account.id === tabAccount.id) : titleFields
	);

	// A platform keeps the shared text until the author asks to write its own.
	let writingOwnText = $state<string>();
	const ownText = $derived(Boolean(tabId) && ownTextAccountIds.has(tabId ?? ''));
	const textLocked = $derived(Boolean(tabId) && !ownText && writingOwnText !== tabId);

	async function writeOwnText() {
		writingOwnText = tabId ?? undefined;
		await tick();
		document.getElementById('post-textarea-0')?.focus();
	}

	function useSharedText(account: SocialAccount) {
		writingOwnText = undefined;
		onResetText(account);
	}

	/** Problems of an account that no field on the page stands for. */
	function accountProblems(accountId: string): ComposerIssue[] {
		return [
			...issuesAt(issues, 'account', tabId, accountId),
			// A platform's tab has no media section, so its media problems are said here.
			...(tabId ? issuesAt(issues, 'media', tabId, accountId) : [])
		];
	}

	/** Problems with settings that are edited in the account's settings dialog. */
	function dialogProblems(accountId: string): ComposerIssue[] {
		return issues
			.filter(
				({ place }) => place.kind === 'setting' && !place.onPage && place.accountId === accountId
			)
			.map(({ issue }) => issue);
	}

	/** A file one account cannot take: the post can still go to the others. */
	function canLeaveOut(issue: ComposerIssue): boolean {
		return Boolean(
			issue.severity === 'error' &&
			issue.mediaId &&
			issue.accountId &&
			selectedAccounts.length > 1 &&
			selectedAccounts.some((account) => account.id === issue.accountId)
		);
	}

	function tabName(accountId: string): string {
		const count = errorCount(accountId);
		const label = tabLabels.get(accountId) ?? '';
		if (count === 0) return label;
		return `${label}, ${count === 1 ? m.compose_destination_issue_count_one() : m.common_issues({ count })}`;
	}

	function errorCount(accountId: string): number {
		return issues.filter(
			({ issue, place }) => issue.severity === 'error' && place.accountId === accountId
		).length;
	}

	// Its buttons take a second row in some languages, and toasts stay clear of it
	// (routes/layout.css). Zero while the keyboard has put it aside.
	let barHeight = $state(0);
	$effect(() => {
		if (!barHeight) return;
		const root = document.documentElement;
		root.style.setProperty('--publish-bar-height', `${barHeight}px`);
		return () => root.style.removeProperty('--publish-bar-height');
	});

	// A time picked earlier (from the calendar, or a saved draft) opens on Schedule.
	let chosenMode = $state<DeliveryMode>();
	const mode = $derived<DeliveryMode>(chosenMode ?? (scheduleLabel ? 'schedule' : 'now'));

	// One title serves every platform until the author asks for separate ones,
	// or the saved titles already differ.
	let separateTitles = $state(false);
	const titlesDiffer = $derived(new Set(titleFields.map((field) => field.value)).size > 1);
	const showSeparateTitles = $derived(titleFields.length > 1 && (separateTitles || titlesDiffer));
	const sharedTitleLimit = $derived(
		titleFields.reduce<number | undefined>((limit, field) => {
			const max = field.definition.constraints?.max_length;
			return max ? Math.min(limit ?? max, max) : limit;
		}, undefined)
	);

	function setSharedTitle(value: string) {
		for (const field of titleFields) onTitleChange(field.account, field.definition.key, value);
	}

	function useOneTitle() {
		separateTitles = false;
		if (titlesDiffer) setSharedTitle(titleFields[0]?.value ?? '');
	}

	const errors = $derived(issues.filter(({ issue }) => issue.severity === 'error'));
	// Before any account exists the post can still be made; publishing leads to connecting one.
	const connectFirst = $derived(Boolean(trialPlatforms) && canConnect);
	// Before a post can be checked, say only what it still lacks.
	const startHint = $derived.by(() => {
		if (!hasContent && uploadNote) return uploadNote;
		if (!hasContent) {
			return selectedAccounts.length > 0
				? m.simple_compose_checklist_add_content()
				: m.simple_compose_checklist_start();
		}
		return connectFirst
			? m.simple_compose_checklist_connect()
			: m.simple_compose_checklist_choose_accounts();
	});
	const blocked = $derived(!connectFirst && (mode === 'now' ? !canPublishNow : !canSchedule));
	// Before anything is added the page says where to start instead.
	const blockedReason = $derived(
		!blocked || !started ? '' : mode === 'now' ? publishBlockedReason : scheduleBlockedReason
	);
	const primaryLabel = $derived(
		connectFirst
			? m.simple_compose_connect_to_publish()
			: mode === 'now'
				? m.compose_publish_now()
				: mode === 'queue'
					? queueSlot && planAccountTimes.length === 0
						? m.compose_schedule_selected_time({ schedule: queueSlot })
						: m.simple_compose_plan_button()
					: scheduleLabel
						? m.compose_schedule_selected_time({ schedule: scheduleLabel })
						: m.simple_compose_choose_time()
	);

	const planHint = $derived(
		!queueSlot
			? m.simple_compose_plan_hint()
			: planAccountTimes.length > 0
				? m.simple_compose_plan_from({ time: queueSlot })
				: m.simple_compose_plan_next({ time: queueSlot })
	);
	const deliveryOptions = $derived([
		{ value: 'now', label: m.compose_publish_now(), hint: m.simple_compose_now_hint() },
		{
			value: 'schedule',
			label: m.simple_compose_schedule(),
			hint: scheduleLabel || m.simple_compose_schedule_hint()
		},
		{ value: 'queue', label: m.simple_compose_plan(), hint: planHint }
	]);

	// What stopped the post is shown at the top; after the button far below it was
	// pressed, bring the reader there. A failed autosave never moves the page.
	let showsSubmitError = false;
	function showSubmitError(notice: HTMLElement) {
		if (!showsSubmitError) return;
		showsSubmitError = false;
		notice.scrollIntoView({ block: 'center' });
	}

	function runPrimary() {
		showsSubmitError = true;
		if (connectFirst) onConnect();
		else if (mode === 'now') onPublishNow();
		else if (mode === 'queue') onQueue();
		else if (scheduleLabel) onSchedule();
		else onChooseTime();
	}
</script>

{#snippet heading(title: string, id: string)}
	<h2 {id} class="text-base font-semibold">{title}</h2>
{/snippet}

{#snippet fromLibrary()}
	<Button
		type="button"
		variant="ghost"
		size="sm"
		class="min-h-11 text-muted-foreground md:min-h-9"
		disabled={Boolean(addMediaBlockedReason)}
		title={addMediaBlockedReason || undefined}
		onclick={onOpenLibrary}
		data-testid="simple-composer-open-library"
	>
		<ThemeIcon role="media" class="size-4" />
		{m.simple_compose_media_library()}
	</Button>
{/snippet}

<!-- What is wrong with a field, right under it. On All a problem names its account. -->
{#snippet problems(list: ComposerIssue[], named: boolean)}
	{#if list.length > 0}
		<ul class="mt-1.5 space-y-0.5 text-xs" data-testid="simple-composer-problems">
			{#each list as issue (issue.id)}
				<li
					class={[
						'wrap-anywhere',
						issue.severity === 'error' ? 'text-destructive' : 'text-muted-foreground'
					]}
				>
					{named && issue.targetLabel ? `${issue.targetLabel} · ${issue.message}` : issue.message}
					{#if canLeaveOut(issue)}
						<!-- One account that cannot take the file must not hold up the others. -->
						<button
							type="button"
							class="block min-h-11 text-start font-medium text-foreground underline underline-offset-4 md:min-h-8"
							onclick={() => issue.accountId && onToggleAccount(issue.accountId)}
							data-testid="simple-composer-leave-out"
						>
							{m.simple_compose_leave_out_account({ account: issue.targetLabel ?? '' })}
						</button>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
{/snippet}

{#snippet status()}
	{#if !started}
		<p class="text-sm text-muted-foreground">{startHint}</p>
	{:else if blockedReason}
		<!-- What stops this way of posting is said once, below. -->
	{:else if errors.length > 0}
		<p class="text-sm text-muted-foreground">
			{errors.length === 1
				? m.compose_social_set_issue_one()
				: m.compose_social_set_issue_other({ count: errors.length })}
		</p>
	{:else if !checked}
		<p class="text-sm text-muted-foreground">{m.common_loading()}</p>
	{:else if onWriteText}
		<p class="text-sm text-muted-foreground">{m.simple_compose_checklist_without_text()}</p>
		{@render statusLink(m.simple_compose_write_text(), onWriteText, 'simple-composer-write-text')}
	{:else}
		<p class="flex items-center gap-1.5 text-sm text-muted-foreground">
			<ThemeIcon role="check" class="size-4 shrink-0" />
			{m.simple_compose_checklist_ready()}
		</p>
	{/if}
{/snippet}

<!-- Leads from the line at the foot to the field it speaks of. -->
{#snippet statusLink(label: string, onclick: () => void, testId: string)}
	<Button
		type="button"
		variant="link"
		class="h-auto min-h-11 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground md:min-h-9"
		{onclick}
		data-testid={testId}
	>
		{label}
	</Button>
{/snippet}

<!-- On a phone the whole page scrolls and the publish bar sticks to its foot. A form that scrolled by
	itself would sit wrong under an iPhone's keyboard, which covers the page instead of shrinking it. -->
<div class="flex flex-1 flex-col md:min-h-0" data-testid="simple-composer">
	<!-- One sheet for the form on a tinted page, with the preview beside it. -->
	<div
		class={['flex-1 md:min-h-0 md:overflow-y-auto', !delivered && 'bg-muted/40']}
		data-keyboard-room
		data-testid="simple-composer-scroll"
	>
		{@render feedback()}
		<div
			class={[
				'mx-auto w-full max-w-7xl grid-cols-[minmax(0,1fr)] gap-6 px-3 py-4 md:px-8 md:py-8 lg:grid-cols-[minmax(0,1fr)_23rem] lg:gap-8',
				delivered ? 'hidden' : 'grid'
			]}
		>
			<div
				class="min-w-0 rounded-2xl border bg-card px-4 pt-5 pb-2 shadow-xs md:px-9 md:pt-8"
				data-testid="simple-composer-sheet"
			>
				<h1 class="mb-6 text-xl font-semibold tracking-tight md:mb-7 md:text-2xl">
					{m.common_new_post()}
				</h1>
				{#if error}
					<div class="mb-5" {@attach showSubmitError}>
						<InlineNotice
							tone="error"
							message={error}
							dismissLabel={m.common_dismiss()}
							onDismiss={onDismissError}
						/>
					</div>
				{/if}

				<section class="pb-6" aria-labelledby="simple-composer-accounts-title">
					<div class="flex min-h-8 items-center justify-between gap-3">
						{@render heading(m.simple_compose_accounts_title(), 'simple-composer-accounts-title')}
						{#if coveredAccounts.length > 1}
							<Button
								type="button"
								variant="ghost"
								size="sm"
								class="-me-2 text-muted-foreground [@media(pointer:coarse)]:min-h-11"
								data-testid="simple-composer-select-all"
								onclick={allSelected ? onClearAccounts : onSelectAllAccounts}
							>
								{allSelected ? m.media_deselect_all() : m.common_select_all()}
							</Button>
						{/if}
					</div>
					{#if accountLoadError}
						<p class="mt-3 text-sm text-destructive" role="alert">{accountLoadError}</p>
					{:else if accountsLoading && accounts.length === 0}
						<p class="mt-3 flex items-center gap-2 text-sm text-muted-foreground" role="status">
							<ProtectedIcon
								icon="loading"
								class="size-4 animate-spin motion-reduce:animate-none"
							/>
							{m.compose_accounts_loading()}
						</p>
					{:else}
						{#if trialPlatforms}
							<p class="mt-2 text-sm text-muted-foreground">{m.simple_compose_trial_hint()}</p>
							<ul class="mt-3 flex flex-wrap gap-2" data-testid="simple-composer-trial-platforms">
								{#each trialPlatforms as platform (platform.key)}
									<li>
										<button
											type="button"
											class={[
												'flex min-h-11 items-center gap-1.5 rounded-md border px-3 text-sm transition-colors md:min-h-9',
												platform.selected
													? 'border-primary font-medium'
													: 'text-muted-foreground hover:border-foreground/40 hover:text-foreground'
											]}
											aria-pressed={platform.selected}
											onclick={() => onToggleTrialPlatform(platform.key)}
										>
											{platform.name}
											{#if platform.closed}<span class="text-xs font-normal text-muted-foreground"
													>· {platform.closed}</span
												>{/if}
											{#if platform.selected}<ThemeIcon
													role="check"
													class="size-4 shrink-0 text-primary"
												/>{/if}
										</button>
									</li>
								{/each}
							</ul>
						{:else if accounts.length === 0}
							<p class="mt-2 text-sm text-muted-foreground">{m.simple_compose_no_accounts()}</p>
						{/if}
						<ul class="mt-3 flex flex-wrap gap-2" data-testid="simple-composer-accounts">
							{#each accounts as account (account.id)}
								{@const selected = selectedIds.has(account.id)}
								<!-- A paused account can be taken off a post, not put on one. -->
								{@const paused = Boolean(account.paused_by_plan)}
								<li class="max-w-full">
									<button
										type="button"
										id="simple-composer-account-{account.id}"
										class={[
											'flex min-h-12 max-w-full items-center gap-2.5 rounded-xl border py-1 ps-2 pe-3.5 text-sm transition-colors',
											selected
												? 'border-primary bg-primary/5 font-medium'
												: paused
													? 'text-muted-foreground opacity-60'
													: 'text-muted-foreground hover:border-foreground/40 hover:text-foreground'
										]}
										aria-pressed={selected}
										disabled={paused && !selected}
										title={paused
											? account.paused_reason === 'platform'
												? m.accounts_paused_platform()
												: m.accounts_paused_by_plan()
											: undefined}
										onclick={() => onToggleAccount(account.id)}
									>
										<SocialAccountAvatar
											name={accountLabel(account)}
											platform={account.platform}
											avatarUrl={account.account_avatar_url}
											size="sm"
										/>
										<span class="min-w-0 truncate">
											<bdi>{accountLabel(account)}</bdi>
											<span class="font-normal text-muted-foreground">
												· {destinationPlatformName(account)}</span
											>
										</span>
										{#if paused}
											<span
												class="shrink-0 rounded-full bg-muted px-2 py-0.5 text-xs font-normal text-muted-foreground"
												data-testid="simple-composer-account-paused">{m.workflows_paused()}</span
											>
										{/if}
										{#if selected}<ThemeIcon
												role="check"
												class="size-4 shrink-0 text-primary"
											/>{/if}
									</button>
								</li>
							{/each}
							{#if canConnect}
								<li>
									<Button
										type="button"
										variant="ghost"
										class="min-h-11 text-muted-foreground"
										onclick={onConnect}
									>
										<ThemeIcon role="add" class="size-4" />
										{m.accounts_add_channel()}
									</Button>
								</li>
							{/if}
						</ul>
					{/if}
				</section>

				{#if selectedAccounts.length > 0}
					<Tabs
						value={tabId ?? 'all'}
						onValueChange={(value) => onSelectTab(value === 'all' ? null : value)}
					>
						<TabsList
							class="max-w-full justify-start overflow-x-auto"
							aria-label={m.common_destinations()}
							data-testid="simple-composer-tabs"
						>
							<TabsTrigger id="simple-composer-tab-all" value="all" class="flex-none">
								{m.compose_all_channels()}
							</TabsTrigger>
							{#each selectedAccounts as account (account.id)}
								<TabsTrigger
									id="simple-composer-tab-{account.id}"
									value={account.id}
									class="flex-none gap-1.5"
									aria-label={tabName(account.id)}
								>
									{tabLabels.get(account.id)}
									{#if errorCount(account.id) > 0}
										<span class="size-1.5 shrink-0 rounded-full bg-destructive" aria-hidden="true"
										></span>
									{/if}
								</TabsTrigger>
							{/each}
						</TabsList>
					</Tabs>
				{/if}

				<div class={selectedAccounts.length > 0 ? '' : 'border-t'}>
					{#if !tabAccount}
						<section
							id="simple-composer-media"
							tabindex="-1"
							class="py-7"
							aria-labelledby="simple-composer-media-title"
							ondragover={(event) => event.preventDefault()}
							ondrop={addDroppedFiles}
						>
							<div class="flex flex-wrap items-center justify-between gap-2">
								{@render heading(m.simple_compose_media_title(), 'simple-composer-media-title')}
								{#if mediaCount > 0}
									<div class="-me-2 flex flex-wrap items-center">
										<Button
											type="button"
											variant="ghost"
											size="sm"
											class="min-h-11 text-muted-foreground md:min-h-9"
											disabled={Boolean(addMediaBlockedReason)}
											title={addMediaBlockedReason || undefined}
											onclick={chooseFiles}
										>
											<ThemeIcon role="add" class="size-4" />
											{m.media_picker_add_media()}
										</Button>
										{@render fromLibrary()}
									</div>
								{/if}
							</div>
							<Input
								bind:ref={fileInput}
								type="file"
								multiple
								accept="image/*,video/*"
								class="hidden"
								aria-label={m.simple_compose_media_empty()}
								onchange={addChosenFiles}
								data-testid="simple-composer-file-input"
							/>
							{#if mediaCount === 0}
								<button
									type="button"
									class="mt-3 flex min-h-28 w-full flex-col items-center justify-center gap-1.5 rounded-md border border-dashed border-foreground/25 px-4 py-5 text-center transition-colors hover:border-foreground/50 disabled:cursor-not-allowed disabled:opacity-60"
									disabled={Boolean(addMediaBlockedReason)}
									onclick={chooseFiles}
									data-testid="simple-composer-add-media"
								>
									<ThemeIcon role="upload" class="size-6 text-muted-foreground" />
									<span class="text-sm font-medium">{m.simple_compose_media_empty()}</span>
									<span class="text-xs text-muted-foreground"
										>{finePointer.current
											? m.simple_compose_media_hint()
											: m.simple_compose_media_hint_touch()}</span
									>
								</button>
								<div class="-ms-3 mt-1">{@render fromLibrary()}</div>
							{/if}
							<div class={mediaCount > 0 ? 'mt-3 max-w-xl' : ''}>
								{@render media()}
							</div>
							{@render problems(issuesAt(issues, 'media', null), true)}
						</section>
					{/if}

					<section
						class={['py-7', !tabAccount && 'border-t']}
						aria-label={m.simple_compose_details_title()}
					>
						{#if shownTitleFields.length > 0}
							<div class="mb-4">
								{#if tabAccount || showSeparateTitles}
									{#if !tabAccount}
										<p class="text-sm font-medium">{m.workflows_sample_title()}</p>
									{/if}
									<div class={tabAccount ? '' : 'mt-1 space-y-2'}>
										{#each shownTitleFields as field (field.account.id)}
											{@const limit = field.definition.constraints?.max_length}
											{@const faults = issuesAt(issues, 'title', tabId, field.account.id)}
											<div>
												<label
													class="flex items-baseline justify-between gap-2"
													for="simple-composer-title-{field.account.id}"
												>
													{#if tabAccount}
														<span class="text-sm font-medium">
															{settingLabel(field.definition)}
															{#if field.definition.required}
																<span class="text-destructive" aria-hidden="true">*</span>
															{/if}
														</span>
													{:else}
														<span class="text-xs text-muted-foreground">
															{destinationPlatformName(field.account)} ·
															<bdi>{accountLabel(field.account)}</bdi>
														</span>
													{/if}
													{#if limit}
														<span class="text-xs text-muted-foreground tabular-nums">
															{field.value.length}/{limit}
														</span>
													{/if}
												</label>
												<Input
													id="simple-composer-title-{field.account.id}"
													class="mt-1 h-11"
													value={field.value}
													maxlength={limit}
													disabled={submitting}
													aria-invalid={faults.some((issue) => issue.severity === 'error')}
													oninput={(event) =>
														onTitleChange(
															field.account,
															field.definition.key,
															event.currentTarget.value
														)}
												/>
												{@render problems(faults, false)}
											</div>
										{/each}
									</div>
									{#if !tabAccount}
										<Button
											type="button"
											variant="link"
											class="mt-1 h-auto min-h-9 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground"
											onclick={useOneTitle}
										>
											{m.simple_compose_title_shared()}
										</Button>
									{/if}
								{:else}
									{@const first = titleFields[0]}
									{@const faults = issuesAt(issues, 'title', null)}
									<label
										class="flex items-baseline justify-between gap-2"
										for="simple-composer-title"
									>
										<span class="text-sm font-medium">
											{titleFields.length === 1
												? settingLabel(first.definition)
												: m.workflows_sample_title()}
											{#if titleFields.some((field) => field.definition.required)}
												<span class="text-destructive" aria-hidden="true">*</span>
											{/if}
										</span>
										{#if sharedTitleLimit}
											<span class="text-xs text-muted-foreground tabular-nums">
												{first.value.length}/{sharedTitleLimit}
											</span>
										{/if}
									</label>
									<Input
										id="simple-composer-title"
										class="mt-1 h-11"
										value={first.value}
										maxlength={sharedTitleLimit}
										disabled={submitting}
										aria-invalid={faults.some((issue) => issue.severity === 'error')}
										oninput={(event) => setSharedTitle(event.currentTarget.value)}
									/>
									{@render problems(faults, titleFields.length > 1)}
									{#if titleFields.length > 1}
										<Button
											type="button"
											variant="link"
											class="mt-1 h-auto min-h-9 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground"
											onclick={() => (separateTitles = true)}
										>
											{m.simple_compose_title_per_platform()}
										</Button>
									{/if}
								{/if}
							</div>
						{/if}
						<div>
							<p class="text-sm font-medium">{textLabel}</p>
							<div
								class={[
									'mt-1 rounded-md border px-3 focus-within:border-ring focus-within:ring-2 focus-within:ring-ring/30',
									textLocked ? 'bg-muted/40' : 'bg-background'
								]}
							>
								{@render text(textLocked)}
							</div>
							{@render problems(issuesAt(issues, 'text', tabId), !tabAccount)}
							{#if tabAccount}
								<p
									class="mt-1 flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground"
									data-testid="simple-composer-text-scope"
								>
									{#if textLocked}
										{m.simple_compose_same_text()}
										<Button
											type="button"
											variant="link"
											class="h-auto min-h-11 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground md:min-h-9"
											onclick={writeOwnText}
										>
											{m.simple_compose_own_text_action()}
										</Button>
									{:else}
										{m.simple_compose_own_text_hint({
											platform: destinationPlatformName(tabAccount)
										})}
										<Button
											type="button"
											variant="link"
											class="h-auto min-h-11 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground md:min-h-9"
											onclick={() => useSharedText(tabAccount)}
										>
											{m.compose_reset_field()}
										</Button>
									{/if}
								</p>
								{#if ownMediaAccountIds.has(tabAccount.id)}
									<p class="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground">
										{m.simple_compose_own_media()}
										<Button
											type="button"
											variant="link"
											class="h-auto min-h-11 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground md:min-h-9"
											onclick={() => onOpenFullEditor(tabAccount)}
										>
											{m.simple_compose_open_full_editor()}
										</Button>
									</p>
								{/if}
							{/if}
						</div>
					</section>

					{#if shownAccounts.length > 0}
						<section class="border-t py-7" aria-labelledby="simple-composer-platforms-title">
							{@render heading(m.compose_platform_settings(), 'simple-composer-platforms-title')}
							<div class="divide-y">
								{#each shownAccounts as account (account.id)}
									{@const recovery = accountRecoveryHref(account)}
									{@const faults = recovery ? [] : accountProblems(account.id)}
									{@const hidden = dialogProblems(account.id)}
									<div
										class="py-4 first:pt-3 last:pb-0"
										data-testid="simple-composer-platform-{account.id}"
									>
										<div class="flex flex-wrap items-center justify-between gap-2">
											<div class="flex min-w-0 items-center gap-2">
												<SocialAccountAvatar
													name={accountLabel(account)}
													platform={account.platform}
													avatarUrl={account.account_avatar_url}
													size="sm"
												/>
												<div class="min-w-0">
													<h3 class="truncate text-sm font-medium">
														{destinationPlatformName(account)}
														<span class="font-normal text-muted-foreground">
															· <bdi>{accountLabel(account)}</bdi>
														</span>
													</h3>
													{#if postingAs(account)}
														<p class="truncate text-xs text-muted-foreground">
															{m.compose_posting_to({ name: postingAs(account) })}
														</p>
													{/if}
												</div>
											</div>
											<Button
												type="button"
												variant="ghost"
												size="sm"
												class="min-h-11 shrink-0 text-muted-foreground md:min-h-9"
												onclick={() => onMoreSettings(account)}
											>
												<ThemeIcon role="settings" class="size-4" />
												{m.simple_compose_more_settings()}
											</Button>
										</div>
										{#if recovery}
											<InlineNotice tone="warning" size="compact" class="mt-2">
												<ul class="space-y-0.5">
													{#each accountIssues[account.id] ?? [] as problem (problem)}
														<li>{problem}</li>
													{/each}
												</ul>
												{#snippet actions()}
													<Button variant="ghost" size="sm" href={recovery}>
														{m.compose_recovery_open_account()}
													</Button>
												{/snippet}
											</InlineNotice>
										{/if}
										{@render problems(faults, false)}
										{#if hidden.length > 0}
											<ul class="mt-1.5 space-y-0.5 text-xs">
												{#each hidden as issue (issue.id)}
													<li>
														<button
															type="button"
															class={[
																'min-h-11 text-start underline-offset-2 hover:underline md:min-h-0',
																issue.severity === 'error'
																	? 'text-destructive'
																	: 'text-muted-foreground'
															]}
															onclick={() => onIssue(issue)}
														>
															{issue.message}
														</button>
													</li>
												{/each}
											</ul>
										{/if}
										<div class="mt-3 space-y-3 [&:not(:has(*))]:hidden">
											{@render platformSettings(account)}
										</div>
									</div>
								{/each}
							</div>
						</section>
					{/if}

					{#if draft}
						<section class="border-t py-7" aria-labelledby="simple-composer-delivery-title">
							{@render heading(m.simple_compose_delivery_title(), 'simple-composer-delivery-title')}
							<RadioGroup.Root
								class="mt-2 grid gap-x-6 gap-y-1 sm:grid-cols-3"
								value={mode}
								onValueChange={(value) => {
									chosenMode = value as DeliveryMode;
									onModeChange(chosenMode);
								}}
								aria-labelledby="simple-composer-delivery-title"
							>
								{#each deliveryOptions as option (option.value)}
									<label class="flex min-h-11 cursor-pointer items-start gap-2.5 py-2 text-sm">
										<RadioGroup.Item value={option.value} class="mt-0.5" />
										<span class="min-w-0">
											<span class={['block', mode === option.value && 'font-medium']}>
												{option.label}
											</span>
											<span class="block text-xs text-muted-foreground">{option.hint}</span>
										</span>
									</label>
								{/each}
							</RadioGroup.Root>
							{#if mode === 'queue'}
								<div class="mt-2 space-y-2" data-testid="simple-composer-plan">
									<div class="flex flex-wrap items-center gap-x-3 gap-y-2">
										<span id="simple-composer-plan-label" class="text-sm font-medium">
											{m.posting_plan_label()}
										</span>
										<Select.Root
											type="single"
											value={planId}
											onValueChange={(value) => value && onPlanChange(value)}
										>
											<Select.Trigger
												class="w-full min-w-0 sm:w-64"
												aria-labelledby="simple-composer-plan-label"
											>
												{plans.find((plan) => plan.id === planId)?.name ??
													m.posting_plan_default_name()}
											</Select.Trigger>
											<Select.Content>
												{#each plans as plan (plan.id)}
													<Select.Item value={plan.id}>{plan.name}</Select.Item>
												{/each}
											</Select.Content>
										</Select.Root>
										<a
											href={resolveAppPath('/settings?tab=schedule#posting-plans')}
											class="inline-flex min-h-9 items-center text-sm underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground"
										>
											{m.posting_plans_manage()}
										</a>
									</div>
									{#if planTarget}
										<p class="text-xs text-muted-foreground">{planTarget}</p>
									{/if}
									{#if planCustomary}
										<p class="text-xs text-muted-foreground">{m.simple_compose_plan_customary()}</p>
									{/if}
									{#if planAccountTimes.length > 0}
										<div class="text-xs text-muted-foreground">
											<p>{m.simple_compose_plan_own_times()}</p>
											<ul class="mt-1 space-y-0.5">
												{#each planAccountTimes as entry (entry.account)}
													<li>
														<span class="text-foreground">{entry.account}</span> · {entry.time}
													</li>
												{/each}
											</ul>
										</div>
									{/if}
								</div>
							{/if}
							{#if mode === 'schedule'}
								<div class="mt-2 space-y-2" data-testid="simple-composer-recommended">
									{#if recommendedTimes.length > 0}
										<p id="simple-composer-recommended-label" class="text-sm font-medium">
											{m.compose_recommended_times()}
										</p>
									{/if}
									<div
										class="grid gap-2 sm:grid-cols-3"
										role="group"
										aria-labelledby={recommendedTimes.length > 0
											? 'simple-composer-recommended-label'
											: undefined}
									>
										{#each recommendedTimes as time (time.at)}
											<button
												type="button"
												class={[
													'min-h-11 rounded-xl border px-3 py-2 text-start text-sm transition-colors focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none',
													time.selected ? 'border-primary bg-primary/10' : 'hover:bg-muted/60'
												]}
												aria-pressed={time.selected}
												onclick={() => onPickTime(time.at)}
											>
												<span class="flex items-center gap-1.5 font-medium">
													{time.label}
													<span
														class="rounded-full bg-muted px-1.5 py-px text-[11px] font-normal text-muted-foreground"
													>
														{time.own ? m.compose_time_own() : m.compose_time_common()}
													</span>
												</span>
												{#if time.target}
													<span class="block text-xs text-muted-foreground">{time.target}</span>
												{/if}
											</button>
										{/each}
									</div>
									<Button type="button" variant="outline" class="min-h-11" onclick={onChooseTime}>
										{scheduleLabel
											? m.simple_compose_change_time()
											: m.simple_compose_pick_own_time()}
									</Button>
									{#if scheduleTarget && !recommendedTimes.some((time) => time.selected)}
										<p class="text-xs text-muted-foreground">{scheduleTarget}</p>
									{/if}
								</div>
							{/if}
						</section>
					{/if}

					<p
						class="flex flex-wrap items-center gap-x-2 border-t pt-4 text-sm text-muted-foreground"
					>
						{m.simple_compose_full_editor_hint()}
						<Button
							type="button"
							variant="link"
							class="h-auto min-h-9 px-0 text-foreground underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground"
							onclick={() => onOpenFullEditor()}
							data-testid="simple-composer-open-full"
						>
							{m.simple_compose_open_full_editor()}
						</Button>
					</p>
				</div>
			</div>

			{#if sideColumn.current && preview}
				<aside class="min-w-0" aria-label={m.compose_preview()}>
					<div
						class="sticky top-0 max-h-[calc(100dvh-11rem)] overflow-y-auto rounded-2xl border bg-card p-4 shadow-xs"
					>
						<div data-testid="simple-composer-preview">
							{@render preview()}
						</div>
					</div>
				</aside>
			{/if}
		</div>
	</div>

	<div
		class={[
			'@container/bar shrink-0 border-t bg-background px-4 max-md:sticky max-md:bottom-[var(--mobile-bottom-nav-clearance,0px)] max-md:z-20 md:px-6 lg:px-8',
			delivered && 'hidden'
		]}
		data-testid="simple-composer-actions"
		data-publish-bar={delivered ? undefined : ''}
		bind:offsetHeight={barHeight}
		data-keyboard-collapse
	>
		<!-- Its own width decides, not the screen's: beside the sidebar a wide screen leaves little.
			Up to 56rem the line of text has one row and the buttons the other. -->
		<div
			class="mx-auto flex w-full max-w-7xl flex-wrap items-center justify-end gap-x-2 gap-y-1.5 py-2 @4xl/bar:gap-x-3 @4xl/bar:py-3"
		>
			{#if draft}
				<!-- A platform's declaration ("By posting, you agree to…") stays right above the publish button. -->
				<div
					class="basis-full md:text-end [&:not(:has(*))]:hidden"
					data-testid="simple-composer-notices"
				>
					{@render notices()}
				</div>
				<div
					class="flex min-w-0 flex-1 basis-0 flex-wrap items-center gap-x-3 max-md:min-h-11 @max-4xl/bar:min-h-9 md:@max-4xl/bar:flex-nowrap @4xl/bar:basis-64"
					role="status"
					data-testid="simple-composer-status"
				>
					{@render status()}
					<p
						class="min-w-0 text-xs text-muted-foreground empty:hidden md:text-sm"
						data-testid="simple-composer-blocked"
					>
						{blockedReason}
					</p>
					{#if started && errors.length > 0}
						{@render statusLink(
							m.simple_compose_go_to_issue(),
							() => onIssue(errors[0].issue),
							'simple-composer-issues'
						)}
					{/if}
				</div>
				{@render saveIndicator()}
				<!-- The buttons keep a row of their own, whatever the line above says. -->
				<div class="hidden h-0 basis-full @max-4xl/bar:block"></div>
				{#if preview}
					<Button
						type="button"
						variant="ghost"
						class="min-h-11 lg:hidden @max-4xl/bar:px-2"
						onclick={onPreview}
					>
						<ThemeIcon role="eye" class="size-4" />
						{m.compose_preview()}
					</Button>
				{/if}
				{#if onDelete}
					<Button
						type="button"
						variant="ghost"
						class="min-h-11 text-muted-foreground @max-xl/bar:hidden"
						disabled={busy}
						onclick={onDelete}
					>
						{m.common_delete()}
					</Button>
				{/if}
				<Button
					type="button"
					variant="outline"
					class="min-h-11"
					disabled={busy}
					onclick={onSaveDraft}
				>
					{m.common_save_draft()}
				</Button>
				<Button
					type="button"
					intent="focal"
					multiline
					class="relative min-h-11 min-w-36 @max-4xl/bar:min-w-0 @max-4xl/bar:flex-1 @max-4xl/bar:shrink @max-4xl/bar:basis-38 @max-4xl/bar:px-2 @max-4xl/bar:py-0 @max-4xl/bar:leading-tight @xl/bar:max-w-80"
					disabled={busy || blocked}
					title={blockedReason || undefined}
					onclick={runPrimary}
					data-testid="simple-composer-primary"
				>
					<!-- The circle takes the label's place: beside it, it would push a button to the next row. -->
					{#if busy}
						<span class="absolute inset-0 grid place-items-center">
							<ProtectedIcon
								icon="loading"
								class="size-4 animate-spin motion-reduce:animate-none"
							/>
						</span>
					{/if}
					<!-- In a narrow bar a long label takes two lines, which fit the height the button always has.
						With a zone beside the time it needs smaller type for that. -->
					<span
						class={[
							'@max-4xl/bar:text-balance',
							timesNameZone && mode !== 'now' && '@max-4xl/bar:text-[12px]',
							busy && 'opacity-0'
						]}>{primaryLabel}</span
					>
				</Button>
			{:else}
				<div class="min-w-0 flex-1 basis-64 text-sm text-muted-foreground">{@render notices()}</div>
				{#if preview}
					<Button type="button" variant="ghost" class="min-h-11 lg:hidden" onclick={onPreview}>
						<ThemeIcon role="eye" class="size-4" />
						{m.compose_preview()}
					</Button>
				{/if}
				{@render editActions()}
			{/if}
		</div>
	</div>
</div>
