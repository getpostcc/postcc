import { describe, expect, it } from 'vitest';
import { blueskyIdentifier, isBlueskyAppPassword } from './bluesky-login.ts';

describe('isBlueskyAppPassword', () => {
	it.each(['abcd-1234-efgh-5678', ' ABCD-1234-efgh-5678\n'])('takes %j', (typed) => {
		expect(isBlueskyAppPassword(typed)).toBe(true);
	});

	it.each([
		'',
		'correct horse battery staple',
		'Summer2026!',
		'abcd1234efgh5678',
		'abcd-1234-efgh'
	])('does not take %j', (typed) => {
		expect(isBlueskyAppPassword(typed)).toBe(false);
	});
});

describe('blueskyIdentifier', () => {
	it.each([
		['lin.bsky.social', 'lin.bsky.social'],
		['@lin.bsky.social', 'lin.bsky.social'],
		// As copied from a profile page.
		['\u202A@lin.example.com\u202C ', 'lin.example.com'],
		['https://bsky.app/profile/lin.example.com', 'lin.example.com'],
		['lin', 'lin.bsky.social'],
		['lin.example.com', 'lin.example.com'],
		['lin@example.com', 'lin@example.com'],
		['did:plc:abc', 'did:plc:abc'],
		['  ', '']
	])('reads %j as %j', (typed, expected) => {
		expect(blueskyIdentifier(typed)).toBe(expected);
	});
});
