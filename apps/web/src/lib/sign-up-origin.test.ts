import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type * as SignUpOrigin from './sign-up-origin.ts';

const register = (query = '') => new URL(`https://app.getpostcc.com/register${query}`);

describe('sign-up origin', () => {
	let origin: typeof SignUpOrigin;

	beforeEach(async () => {
		vi.resetModules();
		origin = await import('./sign-up-origin.ts');
	});
	afterEach(() => vi.unstubAllGlobals());

	it.each([
		['directly', '', '', { landing_page: '/register' }],
		[
			'from another site',
			'',
			'https://www.reddit.com/r/youtubers/?q=secret',
			{ referrer: 'www.reddit.com', landing_page: '/register' }
		],
		['from our own site', '', 'https://getpostcc.com/pricing/', { landing_page: '/register' }],
		[
			'from a page of the app',
			'',
			'https://app.getpostcc.com/u/maya',
			{ landing_page: '/register' }
		],
		[
			'from a campaign',
			'?utm_source=newsletter&utm_medium=email&utm_campaign=january',
			'https://mail.google.com/',
			{
				source: 'newsletter',
				medium: 'email',
				campaign: 'january',
				referrer: 'mail.google.com',
				landing_page: '/register'
			}
		],
		[
			'with what the website saw first',
			'?plan=pro&from_page=%2Fchannels%2Fyoutube%2F&from_site=chatgpt.com',
			'https://getpostcc.com/pricing/',
			{ referrer: 'chatgpt.com', landing_page: '/channels/youtube/' }
		],
		[
			'back from a sign-in that failed',
			'?oidc_error=cancelled&from_page=%2Fchannels%2Fyoutube%2F&from_site=www.youtube.com',
			'https://accounts.google.com/',
			{ referrer: 'www.youtube.com', landing_page: '/channels/youtube/' }
		],
		[
			'with an invitation',
			'?redirect=%2Finvite%3Ftoken%3Dsecret',
			'https://mail.google.com/',
			{ source: 'invitation', medium: 'referral', landing_page: '/register' }
		]
	])('knows a person who came %s', (_, query, referrer, expected) => {
		expect(origin.originOf(register(query), referrer)).toEqual(expected);
	});

	it('keeps the first page of a visit and hands it to a sign-in service', () => {
		origin.rememberArrival(register('?from_page=%2F&from_source=x'), '');
		origin.rememberArrival(new URL('https://app.getpostcc.com/login'), 'https://example.com/');
		expect(origin.currentArrival()).toEqual({ source: 'x', landing_page: '/' });
		const query = new URLSearchParams({ return_path: '/' });
		origin.addArrival(query);
		expect(query.toString()).toBe('return_path=%2F&from_source=x&from_page=%2F');
	});

	it('knows nothing when the browser asks not to be tracked', () => {
		vi.stubGlobal('navigator', { globalPrivacyControl: true });
		origin.rememberArrival(register('?utm_source=x'), 'https://example.com/');
		expect(origin.currentArrival()).toBeUndefined();
		const query = new URLSearchParams();
		origin.addArrival(query);
		expect(query.size).toBe(0);
	});
});
