import type {
	NormalizedPublicationFilters,
	NormalizedPublicationHistoryPage,
	NormalizedPublishingOptionsInput,
	PostingPlanQueryAPI,
	RecommendedTimesQueryAPI,
	SchedulingQueryAPI,
	SchedulingPublication
} from '@openpost/query-catalog';
import { client } from '#lib/api/client.ts';
import { m } from '#lib/paraglide/messages.js';
import { queryGET } from './transport';

type QueryTransport = Pick<typeof client, 'GET'>;

export function createSchedulingQueryAPI(transport: QueryTransport): SchedulingQueryAPI {
	return {
		async listPublications(workspaceId, filters, signal) {
			const publications: SchedulingPublication[] = [];
			let offset = 0;
			while (true) {
				const { data, response } = await queryGET({
					signal,
					fallback: m.day_posts_load_failed(),
					request: async (requestSignal) => {
						const result = await transport.GET('/publications', {
							params: { query: publicationQuery(workspaceId, filters, offset) },
							signal: requestSignal
						});
						return { ...result, data: result.error ? undefined : (result.data ?? []) };
					}
				});
				publications.push(...data);
				if (!filters.allPages) break;
				if (response.headers.get('X-Has-More') !== 'true') break;
				const nextOffset = Number(response.headers.get('X-Next-Offset') ?? offset + filters.limit);
				if (!Number.isFinite(nextOffset) || nextOffset <= offset) break;
				offset = nextOffset;
				signal.throwIfAborted();
			}
			return publications;
		},
		async listPublicationEvents(_workspaceId, publicationId, page, signal) {
			const { data, response } = await queryGET({
				signal,
				fallback: m.activity_failed_posts(),
				request: async (requestSignal) => {
					const result = await transport.GET('/publications/{id}/events', {
						params: {
							path: { id: publicationId },
							query: { limit: page.limit, cursor: page.cursor || undefined }
						},
						signal: requestSignal
					});
					return { ...result, data: result.error ? undefined : (result.data ?? []) };
				}
			});
			return { items: data, nextCursor: response.headers.get('X-Next-Cursor') ?? '' };
		},
		async listPostingSchedules(workspaceId, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.settings_schedule_load_failed(),
				request: async (requestSignal) => {
					const result = await transport.GET('/posting-schedules', {
						params: { query: { workspace_id: workspaceId } },
						signal: requestSignal
					});
					return { ...result, data: result.error ? undefined : (result.data ?? []) };
				}
			});
			return data;
		},
		async getNextPostingSlot(workspaceId, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.compose_next_free_slot_failed(),
				request: (requestSignal) =>
					transport.GET('/posting-schedules/next-slot', {
						params: { query: { workspace_id: workspaceId } },
						signal: requestSignal
					})
			});
			return data;
		},
		async getRepostAutomation(workspaceId, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.repost_load_failed(),
				request: (requestSignal) =>
					transport.GET('/repost-automation', {
						params: { query: { workspace_id: workspaceId } },
						signal: requestSignal
					})
			});
			return data;
		},
		async getPublishingOptions(_workspaceId, input, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.compose_load_provider_options_failed(),
				request: (requestSignal) =>
					transport.GET('/accounts/{account_id}/publishing-options/{source}', {
						params: {
							path: { account_id: input.accountId, source: input.source },
							query: publishingOptionsQuery(input)
						},
						signal: requestSignal
					})
			});
			return data;
		}
	};
}

function publicationQuery(
	workspaceId: string,
	filters: NormalizedPublicationFilters,
	offset: number
) {
	return {
		workspace_id: workspaceId,
		status: filters.status || undefined,
		content_profile: filters.contentProfile || undefined,
		platform: filters.platform || undefined,
		search: filters.search || undefined,
		created_from: filters.createdFrom || undefined,
		created_before: filters.createdBefore || undefined,
		calendar_from: filters.calendarFrom || undefined,
		calendar_before: filters.calendarBefore || undefined,
		limit: filters.limit,
		offset
	};
}

function publishingOptionsQuery(input: NormalizedPublishingOptionsInput) {
	return {
		region: input.region,
		locale: input.locale,
		limit: input.limit,
		search: input.search,
		cursor: input.cursor,
		context: input.context
	};
}

export const schedulingQueryAPI = createSchedulingQueryAPI(client);

export function createPostingPlanQueryAPI(
	transport: Pick<typeof client, 'GET' | 'POST'>
): PostingPlanQueryAPI {
	return {
		async listPostingPlans(workspaceId, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.posting_plans_load_failed(),
				request: (requestSignal) =>
					transport.GET('/posting-plans', {
						params: { query: { workspace_id: workspaceId } },
						signal: requestSignal
					})
			});
			return data;
		},
		async placeInPostingPlan(workspaceId, input, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.posting_plan_place_failed(),
				request: (requestSignal) =>
					transport.POST('/posting-plans/{id}/placement', {
						params: { path: { id: input.planId } },
						body: {
							workspace_id: workspaceId,
							account_ids: [...input.accountIds],
							exclude_post_id: input.excludePostId || undefined
						},
						signal: requestSignal
					})
			});
			return data;
		}
	};
}

export const postingPlanQueryAPI = createPostingPlanQueryAPI(client);

export function createRecommendedTimesQueryAPI(
	transport: Pick<typeof client, 'GET'>
): RecommendedTimesQueryAPI {
	return {
		async getRecommendedTimes(workspaceId, accountIds, signal) {
			const { data } = await queryGET({
				signal,
				fallback: m.compose_recommended_times_failed(),
				request: (requestSignal) =>
					transport.GET('/analytics/recommended-times', {
						params: { query: { workspace_id: workspaceId, account_ids: accountIds.join(',') } },
						signal: requestSignal
					})
			});
			return data;
		}
	};
}

export const recommendedTimesQueryAPI = createRecommendedTimesQueryAPI(client);
