// What brought a person to their sign-up. The website and the app are two
// sites, so the website hands over what it saw in the link to the app
// (apps/site/src/site.js). A new account stores it once, as the privacy policy
// says under "Where you signed up from".
//
// Here it lives in this page only: nothing is written to the browser, and
// nothing is read when the browser asks not to be tracked. Ported from
// another version of OpenPost, named in NOTICE.md.
import type { components } from '#lib/api/types.js';
import { productSite } from '#lib/product-site.ts';
import { browserPrivacySignalEnabled } from '@openpost/telemetry';

type SignUpOrigin = components['schemas']['SignUpOrigin'];
type Part = Exclude<keyof SignUpOrigin, '$schema'>;

// The names in a link to the app and in the start of a sign-in with Google.
// They are not utm_*, so that an analytics tool does not count the step to the
// app as a new campaign visit.
const names = {
	source: 'from_source',
	medium: 'from_medium',
	campaign: 'from_campaign',
	referrer: 'from_site',
	landing_page: 'from_page'
} satisfies Record<Part, string>;
const parts = ['source', 'medium', 'campaign', 'referrer', 'landing_page'] satisfies Part[];

const ownSite = new URL(productSite.home).hostname;

function siteOf(address: URL, referrer: string): string {
	const host = URL.parse(referrer)?.hostname ?? '';
	return host === address.hostname || host === ownSite || host.endsWith(`.${ownSite}`) ? '' : host;
}

function filled(part: (name: Part) => string | null): SignUpOrigin {
	return Object.fromEntries(
		parts.flatMap((name) => {
			const value = part(name)?.slice(0, 80);
			return value ? [[name, value]] : [];
		})
	);
}

/** What a page's address and the page before it say about the visit. */
export function originOf(address: URL, referrer: string): SignUpOrigin {
	const query = address.searchParams;
	const handedOver = filled((name) => query.get(names[name]));
	if (Object.keys(handedOver).length > 0) return handedOver;
	const redirect = query.get('redirect') ?? '';
	const seen: SignUpOrigin = redirect.startsWith('/invite?')
		? // It counts for the member who sent it, not for the site the mail is on.
			{ source: 'invitation', medium: 'referral' }
		: {
				source: query.get('utm_source') ?? '',
				medium: query.get('utm_medium') ?? '',
				campaign: query.get('utm_campaign') ?? '',
				referrer: siteOf(address, referrer)
			};
	return filled((name) => (name === 'landing_page' ? address.pathname : (seen[name] ?? null)));
}

let arrival: SignUpOrigin | undefined;

/**
 * Keeps how this visit began. Only the first call counts: someone who goes on
 * to another page still came the same way.
 */
export function rememberArrival(address: URL, referrer: string): void {
	if (arrival || browserPrivacySignalEnabled()) return;
	arrival = originOf(address, referrer);
}

/** How this visit began. Undefined when the browser asks not to be tracked. */
export function currentArrival(): SignUpOrigin | undefined {
	return arrival;
}

/** Hands the arrival to the server on the way to Google or another sign-in service. */
export function addArrival(query: URLSearchParams): void {
	for (const name of parts) {
		const value = arrival?.[name];
		if (value) query.set(names[name], value);
	}
}
