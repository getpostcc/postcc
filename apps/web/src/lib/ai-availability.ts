import { createQuery } from '@tanstack/svelte-query';
import { queryClient } from '#lib/query/client.ts';
import { imageGenerationConfigQuery } from '#lib/query/image-generation.ts';
import { publicationBuilderConfigQuery } from '#lib/query/publication-builds.ts';

/**
 * What this service can do with AI. Without a model the entries are left out
 * everywhere, instead of failing when somebody opens one.
 */
export function createAIAvailability() {
	const config = createQuery(
		() => publicationBuilderConfigQuery(),
		() => queryClient
	);
	return {
		/** Writing, translating and suggesting. */
		get available() {
			return config.data?.available === true;
		},
		/** Known not to write; false until the server has answered. */
		get off() {
			return config.data?.available === false;
		},
		/** Judging a text, such as whether an old post still fits. */
		get decisions() {
			return config.data?.decisions_available === true;
		},
		/** Known not to describe images; false until the server has answered. */
		get captionsOff() {
			return config.data?.image_captions_available === false;
		}
	};
}

/** Whether pictures can be made here. It is a provider of its own beside the text model. */
export function createImageAIAvailability(actorId: () => string) {
	const config = createQuery(
		() => ({ ...imageGenerationConfigQuery(actorId()), enabled: Boolean(actorId()) }),
		() => queryClient
	);
	return {
		get available() {
			return config.data?.available === true;
		}
	};
}
