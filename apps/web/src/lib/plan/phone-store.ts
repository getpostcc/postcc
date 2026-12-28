// A plan bought in a phone app is paid, changed and canceled in its store. The
// server says where it was bought; these are the stores' own pages for it.
import type { components } from '#lib/api/types.js';

type Provider = components['schemas']['WorkspacePlanStanding']['provider'];

export interface PhoneStore {
	name: string;
	/** Where the customer sees their subscriptions. */
	href: string;
}

const stores = {
	app_store: { name: 'App Store', href: 'https://apps.apple.com/account/subscriptions' },
	google_play: { name: 'Google Play', href: 'https://play.google.com/store/account/subscriptions' }
} satisfies Record<Exclude<NonNullable<Provider>, 'paddle'>, PhoneStore>;

/** The store a plan was bought in, or nothing when it was bought here. */
export function phoneStore(provider: Provider | undefined): PhoneStore | undefined {
	return provider && provider !== 'paddle' ? stores[provider] : undefined;
}
