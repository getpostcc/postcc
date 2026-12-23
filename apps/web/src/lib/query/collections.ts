// Collections group a Workspace's media and posts under one name, such as a
// product, a client or a campaign. The server owns membership rules
// (apps/server/internal/services/collections).
import type { components } from '#lib/api/types.js';
import { client } from '#lib/api/client.ts';
import { m } from '#lib/paraglide/messages.js';
import { queryClient } from '#lib/query/client.ts';
import { throwIfProblem } from '#lib/query/run-mutation.ts';
import { queryGET } from '#lib/query/transport.ts';

export type Collection = components['schemas']['Collection'];
export type CollectionPost = components['schemas']['PublicationResponse'];
export type CollectionMedia = components['schemas']['MediaListItem'];

/** Shown for a collection that has no color of its own. */
export const DEFAULT_COLLECTION_COLOR = '#b74c05';

export interface CollectionFields {
	name: string;
	description: string;
	color: string;
}

export interface CollectionList {
	collections: Collection[];
	canEdit: boolean;
}

const root = (workspaceId: string) => ['collections', workspaceId] as const;
export const collectionKeys = {
	root,
	list: (workspaceId: string) => [...root(workspaceId), 'list'] as const,
	posts: (workspaceId: string, id: string) => [...root(workspaceId), id, 'posts'] as const,
	media: (workspaceId: string, id: string) => [...root(workspaceId), id, 'media'] as const,
	mediaChoices: (workspaceId: string, search: string) =>
		[...root(workspaceId), 'media-choices', search] as const,
	postChoices: (workspaceId: string, search: string) =>
		[...root(workspaceId), 'post-choices', search] as const,
	ofPost: (workspaceId: string, postId: string) =>
		[...root(workspaceId), 'of-post', postId] as const
};

export interface PostCollections {
	/** Every collection the post belongs to. */
	all: string[];
	/** Collections the post belongs to through its media; they change only with the media. */
	inherited: string[];
}

function postCollections(data: { collection_ids: string[]; inherited_collection_ids: string[] }) {
	return { all: data.collection_ids ?? [], inherited: data.inherited_collection_ids ?? [] };
}

export function postCollectionsQuery(workspaceId: string, postId: string) {
	return {
		queryKey: collectionKeys.ofPost(workspaceId, postId),
		enabled: Boolean(workspaceId && postId),
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<PostCollections> => {
			const { data } = await queryGET({
				signal,
				fallback: m.collections_load_failed(),
				request: (requestSignal) =>
					client.GET('/workspaces/{workspace_id}/publications/{publication_id}/collections', {
						params: { path: { workspace_id: workspaceId, publication_id: postId } },
						signal: requestSignal
					})
			});
			return postCollections(data);
		}
	};
}

/** Replaces the collections the post was added to directly. */
export async function setPostCollections(
	workspaceId: string,
	postId: string,
	direct: string[]
): Promise<PostCollections> {
	const result = await client.PUT(
		'/workspaces/{workspace_id}/publications/{publication_id}/collections',
		{
			params: { path: { workspace_id: workspaceId, publication_id: postId } },
			body: { collection_ids: direct }
		}
	);
	throwIfProblem(result, m.collections_change_failed());
	const saved = postCollections(result.data!);
	queryClient.setQueryData(collectionKeys.ofPost(workspaceId, postId), saved);
	void refresh(workspaceId);
	return saved;
}

const ITEM_LIMIT = 100;

export function collectionListQuery(workspaceId: string) {
	return {
		queryKey: collectionKeys.list(workspaceId),
		enabled: Boolean(workspaceId),
		staleTime: 30_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<CollectionList> => {
			const { data } = await queryGET({
				signal,
				fallback: m.collections_load_failed(),
				request: (requestSignal) =>
					client.GET('/workspaces/{workspace_id}/collections', {
						params: { path: { workspace_id: workspaceId } },
						signal: requestSignal
					})
			});
			return { collections: data.collections ?? [], canEdit: data.can_edit };
		}
	};
}

export function collectionPostsQuery(workspaceId: string, collectionId: string) {
	return {
		queryKey: collectionKeys.posts(workspaceId, collectionId),
		enabled: Boolean(workspaceId && collectionId),
		staleTime: 15_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<CollectionPost[]> => {
			const { data } = await queryGET({
				signal,
				fallback: m.collections_load_failed(),
				request: (requestSignal) =>
					client.GET('/publications', {
						params: {
							query: { workspace_id: workspaceId, collection_id: collectionId, limit: ITEM_LIMIT }
						},
						signal: requestSignal
					})
			});
			return data ?? [];
		}
	};
}

export function collectionMediaQuery(workspaceId: string, collectionId: string) {
	return {
		queryKey: collectionKeys.media(workspaceId, collectionId),
		enabled: Boolean(workspaceId && collectionId),
		staleTime: 15_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<CollectionMedia[]> => {
			const { data } = await queryGET({
				signal,
				fallback: m.collections_load_failed(),
				request: (requestSignal) =>
					client.GET('/media', {
						params: {
							query: { workspace_id: workspaceId, collection_id: collectionId, limit: ITEM_LIMIT }
						},
						signal: requestSignal
					})
			});
			return data.media ?? [];
		}
	};
}

/** Library media to offer when adding to a collection. */
export function mediaChoicesQuery(workspaceId: string, search: string, enabled: boolean) {
	return {
		queryKey: collectionKeys.mediaChoices(workspaceId, search),
		enabled: Boolean(workspaceId) && enabled,
		staleTime: 15_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<CollectionMedia[]> => {
			const { data } = await queryGET({
				signal,
				fallback: m.collections_load_failed(),
				request: (requestSignal) =>
					client.GET('/media', {
						params: {
							query: {
								workspace_id: workspaceId,
								search: search || undefined,
								sort: 'newest',
								limit: 60
							}
						},
						signal: requestSignal
					})
			});
			return data.media ?? [];
		}
	};
}

/** Recent posts to offer when adding to a collection. */
export function postChoicesQuery(workspaceId: string, search: string, enabled: boolean) {
	return {
		queryKey: collectionKeys.postChoices(workspaceId, search),
		enabled: Boolean(workspaceId) && enabled,
		staleTime: 15_000,
		queryFn: async ({ signal }: { signal: AbortSignal }): Promise<CollectionPost[]> => {
			const { data } = await queryGET({
				signal,
				fallback: m.collections_load_failed(),
				request: (requestSignal) =>
					client.GET('/publications', {
						params: {
							query: { workspace_id: workspaceId, search: search || undefined, limit: 60 }
						},
						signal: requestSignal
					})
			});
			return data ?? [];
		}
	};
}

function refresh(workspaceId: string): Promise<void> {
	return queryClient.invalidateQueries({ queryKey: collectionKeys.root(workspaceId) });
}

// Shows a saved collection at once, then refetches the rest in the background so
// the editor can close as soon as the server confirms the save.
function reconcileSaved(workspaceId: string, saved: Collection) {
	queryClient.setQueryData<CollectionList>(collectionKeys.list(workspaceId), (current) =>
		current
			? {
					...current,
					collections: current.collections.some((item) => item.id === saved.id)
						? current.collections.map((item) => (item.id === saved.id ? saved : item))
						: [...current.collections, saved]
				}
			: current
	);
	void refresh(workspaceId);
}

export async function createCollection(
	workspaceId: string,
	fields: CollectionFields
): Promise<Collection> {
	const result = await client.POST('/workspaces/{workspace_id}/collections', {
		params: { path: { workspace_id: workspaceId } },
		body: fields
	});
	throwIfProblem(result, m.collections_save_failed());
	reconcileSaved(workspaceId, result.data!);
	return result.data!;
}

export async function updateCollection(
	workspaceId: string,
	id: string,
	fields: CollectionFields
): Promise<Collection> {
	const result = await client.PATCH('/workspaces/{workspace_id}/collections/{id}', {
		params: { path: { workspace_id: workspaceId, id } },
		body: fields
	});
	throwIfProblem(result, m.collections_save_failed());
	reconcileSaved(workspaceId, result.data!);
	return result.data!;
}

export async function deleteCollection(workspaceId: string, id: string): Promise<void> {
	const result = await client.DELETE('/workspaces/{workspace_id}/collections/{id}', {
		params: { path: { workspace_id: workspaceId, id } }
	});
	throwIfProblem(result, m.collections_change_failed());
	await refresh(workspaceId);
}

export interface CollectionItemChange {
	add_media_ids?: string[];
	remove_media_ids?: string[];
	add_publication_ids?: string[];
	remove_publication_ids?: string[];
}

export async function changeCollectionItems(
	workspaceId: string,
	id: string,
	change: CollectionItemChange
): Promise<void> {
	const result = await client.POST('/workspaces/{workspace_id}/collections/{id}/items', {
		params: { path: { workspace_id: workspaceId, id } },
		body: change
	});
	throwIfProblem(result, m.collections_change_failed());
	await refresh(workspaceId);
}
