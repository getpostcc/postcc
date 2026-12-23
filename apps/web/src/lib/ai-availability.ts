import { createQuery } from '@tanstack/svelte-query';
import { publicationBuilderConfigQuery } from '#lib/query/publication-builds.ts';

/**
 * Whether this service can write and translate with AI. Without a model the
 * AI buttons are left out, instead of failing when somebody presses one.
 */
export function createAIAvailability() {
	const config = createQuery(() => publicationBuilderConfigQuery());
	return {
		get available() {
			return config.data?.available === true;
		}
	};
}
