/**
 * Addresses of the hosted PostCC service and its public website.
 * The server holds the same facts in apps/server/internal/productbrand/hosted.go.
 */
import { getLocale } from '#lib/paraglide/runtime.js';

const site = 'https://getpostcc.com';

export const productSite = {
	home: site,
	/** Pages of the website, in its Chinese version for Chinese and in English otherwise. */
	get pricing(): string {
		return `${site}${languagePrefix()}/pricing`;
	},
	get terms(): string {
		return `${site}${languagePrefix()}/terms`;
	},
	get refunds(): string {
		return `${site}${languagePrefix()}/terms/#refunds`;
	},
	get privacy(): string {
		return `${site}${languagePrefix()}/privacy`;
	},
	/** Origin of the hosted app, for canonical links on its public pages. */
	app: 'https://app.getpostcc.com',
	/** Where hosted users write to us. */
	support: 'mailto:support@getpostcc.com'
} as const;

/**
 * A policy address from the server, in the app's language when it is one of
 * our own pages. An operator's own address stays as it is.
 */
export function policyURL(href: string | undefined): string | undefined {
	if (href === `${site}/terms`) return productSite.terms;
	if (href === `${site}/privacy`) return productSite.privacy;
	return href;
}

/** Help center articles on the website, in its two languages. */
type HelpArticle = '' | 'getting-started' | 'connect-accounts' | 'failed-posts' | 'ai-assistant';

/**
 * A help center page in the app's language: the Chinese pages for Chinese,
 * the English pages otherwise.
 */
export function helpURL(article: HelpArticle = '', locale: string = getLocale()): string {
	return sitePage(`help/${article ? `${article}/` : ''}`, locale);
}

const developerDocs = 'https://docs.getpostcc.com';

/** Pages of the developer documentation, in its two languages. */
type DeveloperPage = '' | 'tokens' | 'webhooks';

/**
 * A page of the developer documentation in the app's language: the Chinese
 * pages for Chinese, the English pages otherwise.
 */
export function developerDocsURL(page: DeveloperPage = '', locale: string = getLocale()): string {
	const prefix = locale.startsWith('zh') ? '/zh' : '';
	return `${developerDocs}${prefix}/${page ? `${page}/` : ''}`;
}

/** The website's privacy policy in the app's language. */
export function privacyURL(locale: string = getLocale()): string {
	return sitePage('privacy/', locale);
}

function sitePage(path: string, locale: string): string {
	return `${site}${languagePrefix(locale)}/${path}`;
}

function languagePrefix(locale: string = getLocale()): '' | '/zh' {
	return locale.startsWith('zh') ? '/zh' : '';
}

/**
 * The hosted app opens on its sign-in card. The product, plans and operator are
 * presented on the public website, not on a second home page inside the app.
 */
export const hostedHomeInApp: boolean = false;
