// Whether the Workspace collects results and comments: at least one account must
// have that feature on. The account list and feature states share the query
// cache, so every navigation surface reads the same answer without asking twice.
import { createQuery } from '@tanstack/svelte-query';
import {
	accountFeaturesQueryOptions,
	workspaceAccountsQueryOptions
} from '@openpost/query-catalog';
import { noFeatureDestinations, type FeatureDestinations } from '#lib/app-navigation.ts';
import { hasAnyEffectiveEnabled } from '#lib/feature-disabled.ts';
import { queryAPI } from '#lib/query/api.ts';
import { featureQueryAPI } from '#lib/query/features.ts';
import { workspaceCtx } from '#lib/stores/workspace.svelte.ts';

export type CurrentFeatureDestinations = { readonly current: FeatureDestinations };

export function createFeatureDestinations(): CurrentFeatureDestinations {
	const workspaceId = $derived(workspaceCtx.currentWorkspace?.id ?? '');
	const wanted = $derived(Boolean(workspaceId));
	const accountsQuery = createQuery(() => ({
		...workspaceAccountsQueryOptions(queryAPI, workspaceId),
		enabled: wanted
	}));
	const accountIds = $derived((accountsQuery.data ?? []).map((account) => account.id));
	const featuresQuery = createQuery(() => ({
		...accountFeaturesQueryOptions(featureQueryAPI, workspaceId, accountIds),
		enabled: wanted && accountIds.length > 0
	}));
	const current = $derived.by((): FeatureDestinations => {
		if (!wanted) return noFeatureDestinations;
		const features = featuresQuery.data ?? [];
		return {
			analytics: hasAnyEffectiveEnabled(features, 'analytics'),
			comments: hasAnyEffectiveEnabled(features, 'engagement')
		};
	});
	return {
		get current() {
			return current;
		}
	};
}
