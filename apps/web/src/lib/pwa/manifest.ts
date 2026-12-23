import type { ManifestOptions } from 'vite-plugin-pwa';

export const appManifest = {
	id: '/',
	scope: '/',
	name: 'PostCC',
	short_name: 'PostCC',
	description: 'Publish one video to YouTube, TikTok, Instagram and more from one page.',
	theme_color: '#f6f8fd',
	background_color: '#f6f8fd',
	display: 'standalone',
	start_url: '/',
	icons: [
		{
			src: '/assets/brand/pwa-192.png',
			sizes: '192x192',
			type: 'image/png',
			purpose: 'any'
		},
		{
			src: '/assets/brand/pwa-512.png',
			sizes: '512x512',
			type: 'image/png',
			purpose: 'any'
		},
		{
			src: '/assets/brand/pwa-maskable-512.png',
			sizes: '512x512',
			type: 'image/png',
			purpose: 'maskable'
		},
		{
			src: '/assets/brand/icon.svg',
			sizes: 'any',
			type: 'image/svg+xml',
			purpose: 'any'
		}
	]
} satisfies Partial<ManifestOptions>;
