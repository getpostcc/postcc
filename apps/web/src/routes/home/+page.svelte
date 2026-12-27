<!--
	Simple mode's start page. A greeting, then in this order: the first-week
	tasks while any are left (they fold away), what needs the person now, the
	numbers (streak, weekly goal, posts left this month), the next seven days
	with their open slots, the latest drafts, and, once an account collects them,
	recent results and comments waiting for an answer. Everything
	comes from the Workspace's stored state, so tasks tick themselves off.
	Last, once the first post is on its way, how to install the app.
-->
<script lang="ts">
	import { goto } from '$app/navigation';
	import { createInfiniteQuery, createQuery } from '@tanstack/svelte-query';
	import {
		activityPublicationsQueryOptions,
		analyticsOverviewQueryOptions,
		engagementQueryOptions,
		mcpActivityQueryOptions,
		publishingReadinessQueryOptions,
		schedulingPublicationsQueryOptions,
		workspaceAccountsQueryOptions
	} from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import { appBranding } from '#lib/app-branding.svelte.ts';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { accountPublishingReadiness } from '#lib/components/account-publishing-readiness.ts';
	import { preloadComposerWhenIdle } from '#lib/composer/load-composer.ts';
	import HomeAllowance from '#lib/components/home/home-allowance.svelte';
	import HomeAssistant from '#lib/components/home/home-assistant.svelte';
	import HomeAttention from '#lib/components/home/home-attention.svelte';
	import { reconnectWaitsByAccount } from '#lib/reconnect-wait.ts';
	import HomeComments from '#lib/components/home/home-comments.svelte';
	import HomeResults from '#lib/components/home/home-results.svelte';
	import HomeDrafts from '#lib/components/home/home-drafts.svelte';
	import HomeFrame from '#lib/components/home/home-frame.svelte';
	import HomeGoal from '#lib/components/home/home-goal.svelte';
	import HomeGuide, { type GuideTask } from '#lib/components/home/home-guide.svelte';
	import HomeInstall from '#lib/components/home/home-install.svelte';
	import HomeQuestions from '#lib/components/home/home-questions.svelte';
	import HomeStreak from '#lib/components/home/home-streak.svelte';
	import HomeWeek from '#lib/components/home/home-week.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { toUserMessage } from '#lib/errors.ts';
	import { allowanceLevel, postsLeft, upcomingDays } from '#lib/home/workbench.ts';
	import { planPageHref } from '#lib/plan-page.ts';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { createAIAvailability } from '#lib/ai-availability.ts';
	import { isStarterTaskFinished, orderStarterTasks } from '#lib/starter-progress.ts';
	import { starterTaskTitle } from '#lib/starter-task-title.ts';
	import { recentPosts } from '#lib/analytics/post-performance.ts';
	import { accountCatalogQueryAPI } from '#lib/query/accounts.ts';
	import { workspaceAllowanceQuery } from '#lib/query/allowance.ts';
	import { queryAPI } from '#lib/query/api.ts';
	import { analyticsQueryAPI } from '#lib/query/analytics.ts';
	import { createFeatureDestinations } from '#lib/query/feature-destinations.svelte.ts';
	import { developerQueryAPI } from '#lib/query/developer.ts';
	import { inboxQueryAPI } from '#lib/query/inbox.ts';
	import { workspaceRhythmQuery } from '#lib/query/rhythm.ts';
	import { createStarterProgress } from '#lib/query/starter-progress.svelte.ts';
	import {
		claimStarterRewards,
		skipStarterTask,
		type StarterTask
	} from '#lib/query/starter-tasks.ts';
	import { schedulingQueryAPI } from '#lib/query/scheduling.ts';
	import { readLocalStorage, writeLocalStorage } from '#lib/safe-storage.ts';
	import { auth } from '#lib/stores/auth.ts';
	import { gettingStartedStages } from '#lib/stores/getting-started.svelte.ts';
	import { ui } from '#lib/stores/ui.svelte.ts';
	import { showToast } from '#lib/toast.ts';
	import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

	const workspace = $derived(workspaceCtx.currentWorkspace);
	const workspaceId = $derived(workspace?.id ?? '');
	const canEdit = $derived(Boolean(workspace?.can_edit));
	const stage = $derived(gettingStartedStages.stage(workspaceId));

	// The page is opened and left within a day; its week starts at entry.
	const now = new Date();

	const guideWanted = $derived(canEdit && stage !== 'done');
	const progress = createStarterProgress(
		() => workspaceId,
		() => guideWanted
	);
	const starter = $derived(progress.data);
	// The goal, the pause and skipped tasks are the team's; only its admins change them.
	const canManage = $derived(workspace?.role === 'admin');

	const aiWriting = createAIAvailability();

	function rewardLabel(reward: StarterTask['reward']): string {
		if (!reward) return '';
		if (reward.limit_key === 'social_accounts') {
			return m.home_task_reward_accounts({ amount: reward.amount });
		}
		if (reward.limit_key === 'ai_actions_monthly') {
			// Not a reward anybody can use where the server has no AI.
			if (!aiWriting.available) return '';
			return m.home_task_reward_ai({ amount: reward.amount });
		}
		if (reward.limit_key === 'team_members') {
			return m.home_task_reward_members({ amount: reward.amount });
		}
		return m.home_task_reward_posts({ amount: reward.amount });
	}

	function taskWhy(key: string, draftId: string) {
		if (key === 'first_draft') return m.home_task_draft_why();
		if (key === 'first_account') return m.home_step_connect_why();
		if (key === 'first_post')
			return draftId ? m.home_step_publish_draft() : m.home_step_publish_why();
		if (key === 'weekly_goal') return m.home_task_goal_why();
		if (key === 'invite_colleague') return m.home_task_invite_why();
		if (key === 'second_language') return m.home_task_language_why();
		if (key === 'second_platform') return m.home_task_platform_why();
		return m.home_task_busy_week_why();
	}

	/** When a reward that cannot be had today comes, in words. */
	function rewardDay(state: GuideTask['state'], unlockDay: number, day: number): string {
		const tomorrow = unlockDay - day === 1;
		if (state === 'waiting') {
			return tomorrow ? m.home_task_waits_tomorrow() : m.home_task_waits_day({ day: unlockDay });
		}
		if (state !== 'locked') return '';
		return tomorrow ? m.home_task_unlocks_tomorrow() : m.home_task_unlocks_day({ day: unlockDay });
	}

	const tasks = $derived.by((): GuideTask[] => {
		if (!starter) return [];
		const { day, draft_id: draftId } = starter;
		return progress.tasks.map((task) => ({
			key: task.key,
			state: task.state,
			title: starterTaskTitle(task.key),
			why: taskWhy(task.key, draftId),
			reward: rewardLabel(task.reward),
			rewarded: task.rewarded,
			rewardDay: rewardDay(task.state, task.unlock_day, day),
			// The weekly goal is a team setting.
			actionable: task.key !== 'weekly_goal' || canManage
		}));
	});
	const firstPostState = $derived(tasks.find((task) => task.key === 'first_post')?.state);
	// Complete means nothing is left to do or to wait for: a reward still to come is claimed here.
	const complete = $derived(
		tasks.length > 0 && tasks.every((task) => task.state === 'done' || task.state === 'skipped')
	);
	const rewardPending = $derived((starter?.tasks ?? []).some((task) => task.reward_pending));
	const showGuide = $derived(guideWanted && tasks.length > 0 && !complete);
	// Once the first post is out the team is working: its week leads and the tasks fold below it.
	// On the day itself the tasks stay on top, so that the tick is seen.
	const working = $derived(firstPostState === 'done');
	const firstPostOut = $derived(
		firstPostState !== undefined && isStarterTaskFinished(firstPostState)
	);
	// The sign-up questions set up the first post, so they are asked in the first week before it.
	const askProfile = $derived(
		showGuide &&
			canManage &&
			starter !== undefined &&
			!starter.profile.answered &&
			starter.day <= 7 &&
			!firstPostOut
	);

	// A finished Workspace never sees the tasks again on this device.
	let finishedNow = $state(false);
	$effect(() => {
		if (!workspaceId || tasks.length === 0) return;
		if (complete && !rewardPending) {
			if (stage === 'active') finishedNow = true;
			if (stage !== 'done') gettingStartedStages.set(workspaceId, 'done');
		} else if (!stage) {
			gettingStartedStages.set(workspaceId, 'active');
		}
	});

	// A finished task's reward is paid as soon as Home sees it; each is asked for once per visit.
	const claimed = new Set<string>();
	$effect(() => {
		const pending = (starter?.tasks ?? []).filter(
			(task) => task.reward_pending && !claimed.has(task.key)
		);
		if (pending.length === 0 || !workspaceId) return;
		for (const task of pending) claimed.add(task.key);
		void claimStarterRewards(workspaceId)
			.then(announceRewards)
			// The reward stays pending and the next visit asks again.
			.catch(() => undefined);
	});

	/** One message for everything paid at once: which tasks were finished, and what they gave. */
	function announceRewards(paid: StarterTask[]) {
		const totals = new Map<string, number>();
		for (const { reward } of paid) {
			if (reward) totals.set(reward.limit_key, (totals.get(reward.limit_key) ?? 0) + reward.amount);
		}
		const rewards = [...totals]
			.map(([limit_key, amount]) => rewardLabel({ limit_key, amount }))
			.filter(Boolean);
		if (rewards.length === 0) return;
		const list = new Intl.ListFormat(getLocaleTag());
		const titles = orderStarterTasks(paid).map((task) => starterTaskTitle(task.key));
		showToast(m.home_tasks_paid({ tasks: list.format(titles) }), 'success', {
			id: 'starter-rewards',
			description: m.home_tasks_paid_rewards({ rewards: list.format(rewards) }),
			// A phone keeps the next task's button and the navigation at the bottom.
			position: 'top-center',
			duration: 6_000
		});
	}

	// Left alone, the card is open while the first post is still ahead; it is folded once the team
	// is working or nothing is left to do.
	const guideCollapsed = $derived(
		gettingStartedStages.collapsed(workspaceId) ??
			(working || !tasks.some((task) => task.state === 'open' || task.state === 'locked'))
	);

	let goalOpen = $state(false);
	let skipping = $state(false);
	let taskError = $state('');

	function openTask(task: GuideTask) {
		if (task.key === 'weekly_goal') {
			goalOpen = true;
			return;
		}
		if (task.key === 'first_account' || task.key === 'second_platform') return open('/accounts');
		if (task.key === 'invite_colleague') return open('/settings?tab=members');
		const draftId = starter?.draft_id ?? '';
		if ((task.key === 'first_post' || task.key === 'second_language') && draftId) {
			return open(`/publications/${encodeURIComponent(draftId)}`);
		}
		open('/');
	}

	async function skipTask(task: GuideTask, skipped: boolean) {
		if (skipping) return;
		skipping = true;
		taskError = '';
		try {
			await skipStarterTask(workspaceId, task.key, skipped);
		} catch (cause) {
			taskError = toUserMessage(cause, m.common_save_failed());
		} finally {
			skipping = false;
		}
	}

	const scheduledQuery = createQuery(() => ({
		...schedulingPublicationsQueryOptions(schedulingQueryAPI, workspaceId, {
			status: 'scheduled',
			limit: 50,
			allPages: true
		}),
		enabled: Boolean(workspaceId)
	}));
	const failedQuery = createQuery(() => ({
		...activityPublicationsQueryOptions(queryAPI, workspaceId, 'failed', { limit: 5 }),
		enabled: Boolean(workspaceId)
	}));
	const draftsQuery = createQuery(() => ({
		...activityPublicationsQueryOptions(queryAPI, workspaceId, 'draft', { limit: 4 }),
		enabled: Boolean(workspaceId)
	}));
	const accountsQuery = createQuery(() => ({
		...workspaceAccountsQueryOptions(queryAPI, workspaceId),
		enabled: Boolean(workspaceId) && canEdit
	}));
	const readinessQuery = createQuery(() => ({
		...publishingReadinessQueryOptions(accountCatalogQueryAPI, workspaceId),
		enabled: Boolean(workspaceId) && canEdit && (accountsQuery.data?.length ?? 0) > 0,
		select: accountPublishingReadiness
	}));

	// The count moves when posts are queued or sent elsewhere, so every visit asks again.
	const allowanceQuery = createQuery(() => ({
		...workspaceAllowanceQuery(workspaceId),
		refetchOnMount: 'always' as const
	}));
	// Only a plan that counts posts has something to show.
	const postAllowance = $derived.by(() => {
		const allowance = allowanceQuery.data;
		if (!allowance?.posts || allowance.posts.unlimited || allowance.subscriptionRequired) {
			return undefined;
		}
		return { posts: allowance.posts, renewsAt: allowance.renewsAt };
	});

	// A month about to run out is said among the things to deal with, with the way to the plan
	// for those who can open it.
	const allowanceAttention = $derived.by(() => {
		if (!postAllowance || allowanceLevel(postAllowance.posts) === 'fine') return undefined;
		return {
			left: postsLeft(postAllowance.posts) ?? 0,
			limit: postAllowance.posts.limit,
			renews: new Date(postAllowance.renewsAt).toLocaleDateString(getLocaleTag(), {
				month: 'long',
				day: 'numeric'
			}),
			planHref: planPageHref({
				instanceAdmin: Boolean($auth.user?.is_admin),
				workspace,
				workspaceLoading: workspaceCtx.loading,
				workspaces: workspaceCtx.workspaces
			})
		};
	});

	// Posts go out while the page is closed, so every visit asks again.
	const rhythmQuery = createQuery(() => ({
		...workspaceRhythmQuery(workspaceId),
		refetchOnMount: 'always' as const
	}));
	const rhythm = $derived(rhythmQuery.data);

	// Installing is offered to people who already publish, never on the way to a first post.
	const showInstall = $derived(
		firstPostOut || (rhythm?.published ?? 0) > 0 || (rhythm?.streak_weeks ?? 0) > 0
	);

	// Without a goal there is nothing to read, so the card is only for whoever can set one.
	const showGoal = $derived(Boolean(rhythm) && (canManage || (rhythm?.goal ?? 0) > 0));

	const week = $derived(upcomingDays(scheduledQuery.data ?? [], now));
	const failed = $derived(failedQuery.data?.items ?? []);
	const drafts = $derived(draftsQuery.data?.items ?? []);
	const late = $derived(
		(scheduledQuery.data ?? []).filter((publication) =>
			publication.renditions?.some((rendition) => rendition.late_answer_until)
		)
	);
	const reconnectAccounts = $derived(
		(accountsQuery.data ?? []).filter((account) => {
			const readiness = readinessQuery.data?.get(account.id);
			return (
				account.is_active &&
				(readiness?.immediate.action === 'reconnect' || readiness?.scheduled.action === 'reconnect')
			);
		})
	);
	// Results and comments appear once an account collects them.
	const featureDestinations = createFeatureDestinations();
	const resultsQuery = createInfiniteQuery(() => ({
		...analyticsOverviewQueryOptions(analyticsQueryAPI, workspaceId, {
			days: 30,
			sort: 'newest',
			// Each account a post went to is its own item; three posts can take many.
			limit: 30
		}),
		enabled: Boolean(workspaceId) && featureDestinations.current.analytics
	}));
	const recentResults = $derived(recentPosts(resultsQuery.data?.pages[0]?.content ?? [], 3));
	const commentsQuery = createInfiniteQuery(() => ({
		...engagementQueryOptions(inboxQueryAPI, workspaceId, {
			kind: 'comment',
			unreadOnly: true,
			limit: 3
		}),
		enabled: Boolean(workspaceId) && featureDestinations.current.comments
	}));
	// An empty page comes back without items; it still means everything is answered.
	const waitingComments = $derived(
		commentsQuery.data ? (commentsQuery.data.pages[0]?.items ?? []).slice(0, 3) : undefined
	);
	const loadError = $derived(scheduledQuery.error ?? failedQuery.error ?? draftsQuery.error);

	// The assistant card stays until an assistant has called in once, or this
	// person closes it on this device.
	const assistantHiddenKey = $derived(`postcc-home-assistant-hidden:${$auth.user?.id ?? ''}`);
	let assistantDismissed = $state(false);
	const assistantHidden = $derived(
		assistantDismissed || readLocalStorage(assistantHiddenKey) === 'true'
	);
	const assistantCallsQuery = createQuery(() => ({
		...mcpActivityQueryOptions(developerQueryAPI, 1),
		enabled: canEdit && !assistantHidden
	}));
	const showAssistant = $derived(
		canEdit && !assistantHidden && assistantCallsQuery.data?.length === 0
	);

	function dismissAssistant() {
		assistantDismissed = true;
		writeLocalStorage(assistantHiddenKey, 'true');
	}

	const loading = $derived(
		Boolean(workspaceId) && (scheduledQuery.isPending || (guideWanted && progress.loading))
	);

	// Most visits go on to a post, so the publish page's files come in once this page has settled.
	$effect(() => {
		if (canEdit && !loading) return preloadComposerWhenIdle();
	});

	// `/` is the composer only when a new post was asked for.
	function open(href: string) {
		if (href === '/' && !ui.startNewPost()) return;
		void goto(resolveAppPath(href));
	}

	function newPostOn(dateKey: string) {
		if (!ui.startNewPost()) return;
		const params = new URLSearchParams({ date: dateKey, workspace_id: workspaceId });
		void goto(resolveAppPath(`/?${params.toString()}`));
	}
</script>

<svelte:head>
	<title>{m.preview_home()} — {appBranding.profile.display_name}</title>
</svelte:head>

{#snippet guide()}
	{#if taskError}
		<InlineNotice tone="error" message={taskError} />
	{/if}
	<HomeGuide
		{tasks}
		day={starter?.rewards && starter.day <= 7 ? starter.day : undefined}
		collapsed={guideCollapsed}
		canSkip={canManage}
		leading={!askProfile}
		busy={skipping}
		ontoggle={() => gettingStartedStages.setCollapsed(workspaceId, !guideCollapsed)}
		onopen={openTask}
		onskip={skipTask}
		ondismiss={starter?.rewards ? undefined : () => gettingStartedStages.set(workspaceId, 'done')}
	/>
{/snippet}

<HomeFrame {loading}>
	<div class="mx-auto w-full max-w-5xl space-y-4 md:space-y-5" data-testid="home-workbench">
		{#if progress.error && guideWanted}
			<InlineNotice
				tone="error"
				message={toUserMessage(progress.error, m.getting_started_load_failed())}
			>
				{#snippet actions()}
					<Button variant="outline" size="sm" onclick={() => progress.refetch()}>
						{m.common_retry()}
					</Button>
				{/snippet}
			</InlineNotice>
		{/if}
		{#if finishedNow}
			<InlineNotice
				tone="success"
				message={m.getting_started_complete()}
				dismissLabel={m.common_dismiss()}
				onDismiss={() => (finishedNow = false)}
			/>
		{/if}
		{#if loadError}
			<InlineNotice tone="error" message={toUserMessage(loadError, m.activity_failed_posts())} />
		{/if}

		{#if askProfile && starter}
			<HomeQuestions {workspaceId} seatNote={starter.rewards} />
		{/if}
		{#if showGuide && !working}{@render guide()}{/if}

		{#if failed.length > 0 || late.length > 0 || reconnectAccounts.length > 0 || allowanceAttention}
			<HomeAttention
				{failed}
				{late}
				reconnect={reconnectAccounts}
				waits={reconnectWaitsByAccount(scheduledQuery.data ?? [])}
				allowance={allowanceAttention}
				{workspaceId}
				{canEdit}
			/>
		{/if}

		{#if showAssistant}
			<HomeAssistant ondismiss={dismissAssistant} />
		{/if}

		<!-- The numbers: streak, this week's goal, and the month's posts on a plan that counts them. -->
		{#if rhythm || postAllowance}
			<!-- Two across on a phone so the week below stays within reach; one row on wide screens. -->
			<div
				class="grid grid-cols-2 gap-3 md:gap-5 lg:auto-cols-fr lg:grid-flow-col lg:grid-cols-none"
			>
				{#if rhythm}
					<div class={showGoal ? '' : 'col-span-2 lg:col-span-1'}>
						<HomeStreak {rhythm} {workspaceId} {canManage} />
					</div>
					{#if showGoal}
						<div><HomeGoal {rhythm} {workspaceId} {canManage} bind:open={goalOpen} /></div>
					{/if}
				{/if}
				{#if postAllowance}
					<div class="col-span-2 lg:col-span-1">
						<HomeAllowance posts={postAllowance.posts} renewsAt={postAllowance.renewsAt} />
					</div>
				{/if}
			</div>
		{/if}

		<!-- On wide screens the week takes the first column and the drafts sit beside it. -->
		<div
			class={[
				'grid grid-cols-1 items-start gap-4 md:gap-5',
				drafts.length > 0 && 'lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]'
			]}
		>
			<HomeWeek days={week} {canEdit} onadd={(day) => newPostOn(day.key)} />
			{#if drafts.length > 0}
				<HomeDrafts {drafts} />
			{/if}
		</div>

		{#if showGuide && working}{@render guide()}{/if}

		<!-- How recent posts did and who is waiting for an answer, side by side on wide screens. -->
		{#if recentResults.length > 0 || waitingComments}
			<div class="grid grid-cols-1 items-start gap-4 md:gap-5 lg:grid-cols-2">
				{#if recentResults.length > 0}
					<HomeResults posts={recentResults} />
				{/if}
				{#if waitingComments}
					<HomeComments items={waitingComments} canReply={canEdit} />
				{/if}
			</div>
		{/if}

		{#if showInstall}<HomeInstall />{/if}
	</div>
</HomeFrame>
