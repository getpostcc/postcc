<!--
	After an account is connected, the short navigation asks once whether to
	manage its comments and see its results, instead of leaving both off until
	someone finds the account's settings. It asks for every account whose
	choices nobody has made yet, whichever way it was connected, and either
	answer is saved as a decision so the question does not come back.
-->
<script lang="ts">
	import { createQuery } from '@tanstack/svelte-query';
	import {
		accountFeaturesQueryOptions,
		featureQueryKeys,
		workspaceAccountsQueryOptions
	} from '@openpost/query-catalog';
	import { Button } from '@openpost/ui/components/button';
	import { Checkbox } from '@openpost/ui/components/checkbox';
	import { Label } from '@openpost/ui/components/label';
	import { client } from '#lib/api/client.ts';
	import { toUserMessage } from '#lib/errors.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { queryAPI } from '#lib/query/api.ts';
	import { queryClient } from '#lib/query/client.ts';
	import { featureQueryAPI } from '#lib/query/features.ts';
	import { showToast } from '#lib/toast.ts';
	import { formatSocialAccountLabel } from '#lib/utils.ts';

	type Asked = 'engagement' | 'analytics';
	const asked: Asked[] = ['engagement', 'analytics'];

	let { workspaceId }: { workspaceId: string } = $props();

	const accountsQuery = createQuery(() => ({
		...workspaceAccountsQueryOptions(queryAPI, workspaceId),
		enabled: Boolean(workspaceId)
	}));
	const accounts = $derived((accountsQuery.data ?? []).filter((account) => account.is_active));
	const featuresQuery = createQuery(() => ({
		...accountFeaturesQueryOptions(
			featureQueryAPI,
			workspaceId,
			accounts.map((account) => account.id)
		),
		enabled: Boolean(workspaceId) && accounts.length > 0
	}));

	// Per account, the asked features it offers that nobody has decided yet.
	const questions = $derived.by(() => {
		const features = featuresQuery.data ?? [];
		return accounts
			.map((account) => ({
				account,
				open: asked.filter((feature) =>
					features.some(
						(state) =>
							state.social_account_id === account.id &&
							state.feature === feature &&
							state.availability === 'available' &&
							!state.stored_exists
					)
				)
			}))
			.filter((question) => question.open.length > 0)
			.slice(0, 3);
	});

	// Both start ticked: that is why most people connect an account.
	let unticked = $state<Record<string, boolean>>({});
	let saving = $state('');

	function key(accountId: string, feature: Asked) {
		return `${accountId}:${feature}`;
	}

	async function answer(accountId: string, open: Asked[], accept: boolean) {
		if (saving) return;
		saving = accountId;
		try {
			const { error } = await client.POST('/account-features', {
				body: {
					workspace_id: workspaceId,
					choices: open.map((feature) => ({
						account_id: accountId,
						feature,
						enabled: accept && !unticked[key(accountId, feature)],
						source: 'user_save'
					}))
				}
			});
			if (error) throw new Error(m.common_save_failed(), { cause: error });
			await queryClient.invalidateQueries({ queryKey: featureQueryKeys.all(workspaceId) });
			if (accept) showToast(m.account_features_question_saved(), 'success');
		} catch (cause) {
			showToast(toUserMessage(cause, m.common_save_failed()), 'error');
		} finally {
			saving = '';
		}
	}
</script>

{#each questions as { account, open } (account.id)}
	<section
		class="mb-4 rounded-xl border border-primary/30 bg-card p-4"
		aria-labelledby="feature-question-{account.id}"
		data-testid="account-feature-question"
	>
		<h2 id="feature-question-{account.id}" class="text-sm font-semibold">
			{m.account_features_question({
				account: formatSocialAccountLabel(account.account_username, account.platform)
			})}
		</h2>
		<div class="mt-3 grid gap-2">
			{#each open as feature (feature)}
				{@const id = `feature-question-${account.id}-${feature}`}
				<div class="flex items-start gap-2.5">
					<Checkbox
						{id}
						checked={!unticked[key(account.id, feature)]}
						onCheckedChange={(checked) =>
							(unticked = { ...unticked, [key(account.id, feature)]: !checked })}
					/>
					<Label for={id} class="grid gap-0.5 font-normal">
						<span class="text-sm font-medium">
							{feature === 'engagement'
								? m.account_features_question_comments()
								: m.account_features_question_results()}
						</span>
						<span class="text-xs text-muted-foreground">
							{feature === 'engagement'
								? m.account_features_question_comments_hint()
								: m.account_features_question_results_hint()}
						</span>
					</Label>
				</div>
			{/each}
		</div>
		<div class="mt-4 flex flex-wrap gap-2">
			<Button
				size="sm"
				disabled={Boolean(saving)}
				onclick={() => void answer(account.id, open, true)}>{m.common_save()}</Button
			>
			<Button
				size="sm"
				variant="ghost"
				disabled={Boolean(saving)}
				onclick={() => void answer(account.id, open, false)}
				>{m.account_features_question_decline()}</Button
			>
		</div>
	</section>
{/each}
