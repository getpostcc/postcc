import { describe, expect, it } from 'vitest';
import {
	appEntryPath,
	confinedApproverRedirect,
	isConfinedApprover,
	isMoreNavigationRoute,
	mobileNavigationFor,
	isNavigationItemActive,
	isNavigationItemAvailable,
	isSidebarDestinationActive,
	primaryNavigation,
	sidebarNavigationGroups,
	type InterfaceMode
} from './app-navigation.ts';

// Everything a server can be set up with is on, unless a test turns it off.
const everythingOn = { client_reviews_enabled: true, short_links_enabled: true };
const admin = {
	...everythingOn,
	role: 'admin',
	can_approve: false,
	can_edit: true,
	review_only_access: false
};
const editor = { ...admin, role: 'editor' };
const viewer = { ...admin, role: 'viewer', can_edit: false };
const approver = { ...admin, role: 'approver', can_approve: true, can_edit: false };
const confinedApprover = { ...approver, review_only_access: true };

function availableIDs(workspace: typeof admin) {
	return primaryNavigation
		.filter((item) => isNavigationItemAvailable(item, workspace))
		.map((item) => item.id);
}

const everythingButReview = [
	'new',
	'publications',
	'communications',
	'analytics',
	'links',
	'ideate',
	'studio',
	'media',
	'collections',
	'workflows',
	'accounts',
	'settings'
];

describe('review-only approver access', () => {
	it('confines only an approver whose workspace turned it on', () => {
		expect(isConfinedApprover(confinedApprover)).toBe(true);
		for (const workspace of [admin, editor, viewer, approver, null, undefined]) {
			expect(isConfinedApprover(workspace)).toBe(false);
		}
	});

	it('shows a confined approver only Posts and Review', () => {
		expect(availableIDs(confinedApprover)).toEqual(['publications', 'review']);
	});

	it('leaves navigation unchanged for everyone else', () => {
		expect(availableIDs(admin)).toEqual(everythingButReview);
		expect(availableIDs(editor)).toEqual(everythingButReview);
		expect(availableIDs(viewer)).toEqual(everythingButReview);
		expect(availableIDs(approver)).toEqual([
			'new',
			'publications',
			'review',
			...everythingButReview.slice(2)
		]);
	});

	it('keeps a confined approver on review, posts, notifications and personal settings', () => {
		for (const [path, tab] of [
			['/review', null],
			['/publications', null],
			['/publications/post-1', null],
			['/inbox/notifications', null],
			['/settings', 'profile'],
			['/settings', 'account'],
			['/settings', 'preferences'],
			['/settings', 'notifications'],
			['/settings', 'security'],
			['/login', null],
			['/invite', null],
			['/legal-acceptance', null],
			['/u/someone', null]
		] as const) {
			expect(confinedApproverRedirect(confinedApprover, path, tab), path).toBeNull();
		}
	});

	it('sends a confined approver from every other workspace route to review', () => {
		for (const [path, tab] of [
			['/', null],
			['/calendar', null],
			['/inbox/engagement', null],
			['/inbox/messages', null],
			['/grow', null],
			['/analytics', null],
			['/analytics/links', null],
			['/analytics/links/clicks', null],
			['/ideate', null],
			['/studio', null],
			['/image-editor/abc', null],
			['/video-editor', null],
			['/templates', null],
			['/media', null],
			['/workflows', null],
			['/workflows/reposts', null],
			['/accounts', null],
			['/draft-import', null],
			['/settings', null],
			['/settings', 'general'],
			['/settings', 'members'],
			['/settings', 'developer'],
			['/settings', 'plan']
		] as const) {
			expect(confinedApproverRedirect(confinedApprover, path, tab), `${path} ${tab}`).toBe(
				'/review'
			);
		}
	});

	it('never redirects anyone else', () => {
		for (const workspace of [admin, editor, viewer, approver]) {
			expect(confinedApproverRedirect(workspace, '/media', null)).toBeNull();
			expect(confinedApproverRedirect(workspace, '/settings', 'general')).toBeNull();
		}
	});
});

describe('Home', () => {
	it('is where the app opens, except for clients who only review', () => {
		expect(appEntryPath(editor)).toBe('/home');
		expect(appEntryPath(null)).toBe('/home');
		expect(appEntryPath(approver)).toBe('/review');
	});

	it('has its own place on the phone bar instead of lighting up More', () => {
		expect(isMoreNavigationRoute('/home')).toBe(false);
	});

	it('puts Media on the phone bar until an account collects comments', () => {
		const ids = (comments: boolean) =>
			mobileNavigationFor({ analytics: false, comments }).map((item) => item.id);
		expect(ids(false)).toEqual(['publications', 'new', 'media']);
		expect(ids(true)).toEqual(['publications', 'new', 'communications']);
		expect(isMoreNavigationRoute('/media')).toBe(false);
		expect(isMoreNavigationRoute('/media', { analytics: false, comments: true })).toBe(true);
	});
});

describe('Links destination', () => {
	function activeIDs(pathname: string) {
		return primaryNavigation
			.filter((item) => isNavigationItemActive(item, pathname))
			.map((item) => item.id);
	}

	it('selects exactly one destination across analytics and link routes', () => {
		expect(activeIDs('/analytics')).toEqual(['analytics']);
		expect(activeIDs('/analytics/links')).toEqual(['links']);
		expect(activeIDs('/analytics/links/clicks')).toEqual(['links']);
		expect(activeIDs('/analytics/links/link-1')).toEqual(['links']);
		expect(activeIDs('/analytics/linksmith')).toEqual(['analytics']);
	});

	it('keeps Links in the phone More menu', () => {
		expect(isMoreNavigationRoute('/analytics/links')).toBe(true);
	});
});

describe('sidebar groups', () => {
	function groupIDs(mode: InterfaceMode, workspace: typeof admin | null) {
		return sidebarNavigationGroups(mode, workspace).map((group) => [
			group.id,
			group.items.map((item) => item.id)
		]);
	}

	it("lists each group's everyday pages, and every page under More features", () => {
		expect(groupIDs('simple', admin)).toEqual([
			['publish', ['publications', 'accounts']],
			['create', ['media', 'ideate']],
			['engage', ['communications']],
			['data', ['analytics']],
			['team', ['members']],
			['ai', ['assistant']]
		]);
		expect(groupIDs('full', admin)).toEqual([
			['publish', ['publications', 'calendar', 'accounts', 'schedule']],
			['create', ['media', 'ideate', 'studio', 'collections']],
			['engage', ['communications']],
			['data', ['analytics', 'links']],
			['team', ['members']],
			['ai', ['assistant', 'workflows']]
		]);
	});

	it('leaves out the pages a member cannot use', () => {
		// A viewer writes nothing and does not set the posting schedule.
		expect(groupIDs('full', viewer)).toEqual([
			['publish', ['publications', 'calendar', 'accounts']],
			['create', ['media', 'studio', 'collections']],
			['engage', ['communications']],
			['data', ['analytics', 'links']],
			['team', ['members']],
			['ai', ['assistant', 'workflows']]
		]);
		// Whoever decides reviews finds Review beside Members in both modes.
		expect(groupIDs('simple', approver)).toContainEqual(['team', ['members', 'review']]);
		// A review-only client gets the two pages the server answers them for.
		for (const mode of ['simple', 'full'] as const) {
			expect(groupIDs(mode, confinedApprover)).toEqual([
				['publish', ['publications']],
				['team', ['review']]
			]);
		}
	});

	function activeIDs(mode: InterfaceMode, pathname: string, settingsTab: string | null = null) {
		const listed = sidebarNavigationGroups(mode, admin).flatMap((group) => group.items);
		return listed
			.filter((item) => isSidebarDestinationActive(item, pathname, settingsTab, listed))
			.map((item) => item.id);
	}

	it('marks one row for the open page', () => {
		// Posts owns the calendar until Calendar has a row of its own.
		expect(activeIDs('simple', '/calendar')).toEqual(['publications']);
		expect(activeIDs('full', '/calendar')).toEqual(['calendar']);
		expect(activeIDs('full', '/publications')).toEqual(['publications']);
		expect(activeIDs('full', '/analytics/links/link-1')).toEqual(['links']);
		expect(activeIDs('simple', '/analytics')).toEqual(['analytics']);
	});

	it('marks a Settings page only on its own tab, whichever name the address uses', () => {
		expect(activeIDs('simple', '/settings', 'members')).toEqual(['members']);
		expect(activeIDs('simple', '/settings', 'team')).toEqual(['members']);
		expect(activeIDs('simple', '/settings', 'mcp')).toEqual(['assistant']);
		expect(activeIDs('full', '/settings', 'schedule')).toEqual(['schedule']);
		// Any other Settings page belongs to Settings itself.
		expect(activeIDs('full', '/settings', 'general')).toEqual([]);
		expect(activeIDs('full', '/settings')).toEqual([]);
		// The same tab name elsewhere means nothing.
		expect(activeIDs('full', '/media', 'members')).toEqual(['media']);
	});
});

describe('a server without client reviews or link domains', () => {
	const off = { client_reviews_enabled: false, short_links_enabled: false };

	function sidebarIDs(workspace: typeof admin) {
		return sidebarNavigationGroups('full', workspace).flatMap((group) =>
			group.items.map((item) => item.id)
		);
	}

	it('lists Review and Links nowhere', () => {
		expect(sidebarIDs(approver)).toContain('review');
		expect(sidebarIDs(admin)).toContain('links');
		for (const member of [admin, editor, viewer, approver, confinedApprover]) {
			const workspace = { ...member, ...off };
			expect(sidebarIDs(workspace)).not.toContain('review');
			expect(sidebarIDs(workspace)).not.toContain('links');
			expect(availableIDs(workspace)).not.toContain('review');
			expect(availableIDs(workspace)).not.toContain('links');
		}
	});

	it('reads a server that does not say as one without them', () => {
		const { client_reviews_enabled: _, short_links_enabled: __, ...silent } = approver;
		expect(isNavigationItemAvailable(item('review'), silent)).toBe(false);
		expect(isNavigationItemAvailable(item('links'), silent)).toBe(false);
	});

	it('takes a client who only reviews to Posts instead of the closed page', () => {
		const workspace = { ...confinedApprover, ...off };
		expect(appEntryPath(workspace)).toBe('/publications');
		expect(confinedApproverRedirect(workspace, '/media', null)).toBe('/publications');
		expect(appEntryPath({ ...approver, ...off })).toBe('/home');
	});

	function item(id: (typeof primaryNavigation)[number]['id']) {
		return primaryNavigation.find((candidate) => candidate.id === id)!;
	}
});
