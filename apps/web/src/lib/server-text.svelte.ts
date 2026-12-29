// The server writes setting names, option names, help and validation messages
// in English. This shows them in the reader's language from one catalogue per
// language in ./server-text. Text without a translation stays in English.
// See docs/development/server-text.md.
import * as z from 'zod/mini';
import { m } from '#lib/paraglide/messages.js';
import { getLocale } from '#lib/paraglide/runtime.js';
import { PRODUCT_NAME } from '@openpost/query-catalog';
import { productSite } from '#lib/product-site.ts';
import { getPlatformName } from '#lib/utils.ts';

const UPSTREAM_NAME = 'OpenPost';

const catalogFile = z.object({
	// English text exactly as the server sends it, to its translation.
	text: z.record(z.string(), z.string()),
	// [regular expression, translation]. {1}, {2}… insert the captured groups,
	// which are translated first when they are in the catalogue themselves.
	patterns: z._default(z.array(z.tuple([z.string(), z.string()])), [])
});

interface Catalog {
	text: Map<string, string>;
	patterns: Array<{ match: RegExp; text: string }>;
}

const files = import.meta.glob('./server-text/*.json', { import: 'default' });
let loaded = $state.raw<{ locale: string; catalog: Catalog } | null>(null);

function translate(catalog: Catalog, text: string): string {
	const exact = catalog.text.get(text);
	if (exact !== undefined) return exact;
	for (const pattern of catalog.patterns) {
		const found = pattern.match.exec(text);
		if (!found) continue;
		return pattern.text.replace(/\{(\d)\}/g, (_, group: string) =>
			translate(catalog, found[Number(group)] ?? '')
		);
	}
	return text;
}

// Loads the catalogue of a language. The app calls it on start and when the
// language changes; a language without a catalogue keeps the English text.
export async function loadServerText(locale: string = getLocale()): Promise<void> {
	const load = files[`./server-text/${locale}.json`];
	if (!load) {
		loaded = null;
		return;
	}
	const file = catalogFile.parse(await load());
	loaded = {
		locale,
		catalog: {
			text: new Map(Object.entries(file.text)),
			patterns: file.patterns.map(([match, text]) => ({ match: new RegExp(match), text }))
		}
	};
}

// Sentences of the server that have words of their own in every language.
const ownWords = new Map<string, () => string>([
	// deliveryfailure.NotReconnected
	[
		'This account was not reconnected within seven days, so the post did not go out. Reconnect the account, then publish the post again.',
		m.reconnect_wait_expired
	],
	// deliveryfailure.NotAnswered
	[
		'The account was reconnected more than 24 hours after the planned time, and nobody decided whether to still send this post. It did not go out. You can still send it now.',
		m.late_post_unanswered
	],
	// deliveryfailure.mediaNotRead
	[
		"One of this post's files could not be read, so the post did not go out. It is tried again automatically. If that keeps failing, upload the file again.",
		m.local_media_unreadable
	],
	// disabledaccounts.SignInMessage and SendMessage
	[
		'This account is disabled. Contact support to use it again.',
		() => m.auth_account_disabled({ email: productSite.support.replace('mailto:', '') })
	],
	[
		"The owner's account is disabled, so nothing can be sent. Your drafts are kept.",
		m.workspace_owner_disabled
	]
]);

export function serverText(text: string): string {
	if (!text) return text;
	const own = ownWords.get(text);
	if (own) return own();
	const account = accountTrouble(text);
	if (account) return account;
	const catalog = loaded?.locale === getLocale() ? loaded.catalog : null;
	const one = (part: string) => (catalog ? translate(catalog, part) : part);
	return productName(blockingIssues(text, one, catalog !== null) ?? one(text));
}

// A server that hosts accounts, such as a Mastodon server, answered PostCC's
// request for its limits with an error. The server passes that error on as is.
function accountTrouble(text: string): string | null {
	const found = /^loading \S+ instance configuration: (.*)$/s.exec(text);
	if (!found) return null;
	return /\bstatus 40[13]\b/.test(found[1])
		? m.server_text_account_sign_in_expired()
		: m.server_text_account_unreachable();
}

// The server refuses to schedule or publish a post with blocking issues in one
// sentence followed by each issue as "provider: message", joined by "; ".
const BLOCKED =
	'This post has errors that block publishing. Fix the issues listed on the post, then try again.';

function blockingIssues(text: string, one: (part: string) => string, translated: boolean) {
	if (!text.startsWith(`${BLOCKED}: `)) return null;
	const issues = text
		.slice(BLOCKED.length + 2)
		.split('; ')
		.map((issue) => {
			const found = /^([a-z][a-z0-9_]*): (.+)$/.exec(issue);
			if (!found) return one(issue);
			return translated
				? `${getPlatformName(found[1])}：${one(found[2])}`
				: `${getPlatformName(found[1])}: ${one(found[2])}`;
		});
	return translated ? `${one(BLOCKED)}${issues.join('；')}` : `${BLOCKED} ${issues.join('; ')}`;
}

// The server's text is shared with upstream and names OpenPost; readers know
// the product as PostCC. Lower-case identifiers keep the upstream spelling.
function productName(text: string): string {
	return text
		.replaceAll(`an ${UPSTREAM_NAME}`, `a ${PRODUCT_NAME}`)
		.replaceAll(`An ${UPSTREAM_NAME}`, `A ${PRODUCT_NAME}`)
		.replaceAll(UPSTREAM_NAME, PRODUCT_NAME);
}

// Option values are stored as identifiers such as followers_only or creativeCommon.
export function serverOptionText(option: string): string {
	const words = option
		.replace(/([a-z])([A-Z])/g, '$1 $2')
		.replaceAll('_', ' ')
		.toLowerCase();
	return serverText(words.charAt(0).toUpperCase() + words.slice(1));
}

void loadServerText();
