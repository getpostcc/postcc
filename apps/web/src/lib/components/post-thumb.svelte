<!-- A post's picture in lists and on the calendar: its first image or video
     poster. Without one it is a plain tile, or nothing when `placeholder` is off. -->
<script lang="ts">
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import type { components } from '#lib/api/types.js';
	import MediaPreviewImage from '#lib/components/media-preview-image.svelte';
	import { getAuthenticatedMediaURL } from '#lib/media-url.ts';
	import { publicationPreviewMedia } from '#lib/publication-preview.ts';

	let {
		publication,
		class: className = 'size-10 rounded-md border',
		placeholder = true
	}: {
		publication: components['schemas']['PublicationResponse'];
		class?: string;
		placeholder?: boolean;
	} = $props();

	const media = $derived(publicationPreviewMedia(publication));
	let missingId = $state('');
	const shown = $derived(media && media.id !== missingId ? media : undefined);
</script>

{#if shown || placeholder}
	<span
		class={[
			'flex shrink-0 items-center justify-center overflow-hidden bg-muted text-muted-foreground',
			className
		]}
		aria-hidden="true"
	>
		{#if shown?.poster_thumbnail_url}
			<img
				src={getAuthenticatedMediaURL(shown.poster_thumbnail_url)}
				alt=""
				loading="lazy"
				class="size-full object-cover"
				onerror={() => (missingId = shown.id)}
			/>
		{:else if shown}
			<MediaPreviewImage
				mediaId={shown.id}
				alt=""
				thumbnailSize="sm"
				class="size-full object-cover"
				onMissing={() => (missingId = shown.id)}
			/>
		{:else}
			<ThemeIcon role="compose" class="size-4" />
		{/if}
	</span>
{/if}
