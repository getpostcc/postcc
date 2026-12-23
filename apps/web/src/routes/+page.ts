import { preloadComposerFor } from '#lib/composer/load-composer.ts';

export function load({ url }: { url: URL }) {
	preloadComposerFor(url);
}
