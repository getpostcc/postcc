import { preloadComposerFor } from '#lib/composer/load-composer.ts';

export const prerender = false;

// Also runs when the pointer reaches a link to a post, so a draft opens from files on their way.
export function load({ url }: { url: URL }) {
	preloadComposerFor(url);
}
