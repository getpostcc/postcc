import type { ReadonlyURL } from '$app/state';
export type PrimaryNavigationItem = {
	id:
		| 'new'
		| 'publications'
		| 'review'
		| 'communications'
		| 'analytics'
		| 'links'
		| 'ideate'
		| 'studio'
		| 'media'
		| 'collections'
		| 'workflows'
		| 'accounts'
		| 'settings';
	label: string;
	href: string;
	family: AppRouteFamily;
	mobile: boolean;
};

export type AppRouteFamily =
	| 'ideate'
	| 'root'
	| 'home'
	| 'publications'
	| 'review'
	| 'communications'
	| 'growth'
	| 'analytics'
	| 'links'
	| 'media'
	| 'collections'
	| 'studio'
	| 'workflows'
	| 'accounts'
	| 'settings'
	| 'local-editors';

const appRouteFamilies = {
	root: ['/'],
	home: ['/home'],
	publications: ['/publications', '/calendar'],
	review: ['/review'],
	communications: ['/inbox', '/grow'],
	growth: ['/grow'],
	ideate: ['/ideate'],
	workflows: ['/workflows'],
	analytics: ['/analytics'],
	links: ['/analytics/links'],
	media: ['/media'],
	collections: ['/collections'],
	studio: [
		'/studio',
		'/image-editor',
		'/video-editor',
		'/quick-cut',
		'/record',
		'/templates',
		'/prompts',
		'/voice-profiles'
	],
	accounts: ['/accounts'],
	settings: ['/settings'],
	'local-editors': ['/video-editor', '/quick-cut', '/record']
} satisfies Record<AppRouteFamily, readonly string[]>;

export const primaryNavigation: PrimaryNavigationItem[] = [
	{ id: 'new', label: 'New post', href: '/', family: 'root', mobile: true },
	{
		id: 'publications',
		label: 'Posts',
		href: '/publications',
		family: 'publications',
		mobile: true
	},
	{
		id: 'review',
		label: 'Review',
		href: '/review',
		family: 'review',
		mobile: true
	},
	{
		id: 'communications',
		label: 'Inbox',
		href: '/inbox/engagement',
		family: 'communications',
		mobile: true
	},
	{
		id: 'analytics',
		label: 'Analytics',
		href: '/analytics',
		family: 'analytics',
		mobile: false
	},
	{
		id: 'links',
		label: 'Links',
		href: '/analytics/links',
		family: 'links',
		mobile: false
	},
	{
		id: 'ideate',
		label: 'Create',
		href: '/ideate',
		family: 'ideate',
		mobile: false
	},
	{
		id: 'studio',
		label: 'Studio',
		href: '/studio',
		family: 'studio',
		mobile: false
	},
	{
		id: 'media',
		label: 'Media',
		href: '/media',
		family: 'media',
		mobile: false
	},
	{
		id: 'collections',
		label: 'Collections',
		href: '/collections',
		family: 'collections',
		mobile: false
	},
	{
		id: 'workflows',
		label: 'Automations',
		href: '/workflows',
		family: 'workflows',
		mobile: false
	},
	{
		id: 'accounts',
		label: 'Accounts',
		href: '/accounts',
		family: 'accounts',
		mobile: false
	},
	{
		id: 'settings',
		label: 'Settings',
		href: '/settings',
		family: 'settings',
		mobile: false
	}
];

/**
 * Simple mode's start page: the first-run guide, then the day's work. It is
 * not a primary destination, so the full navigation and its consumers stay as they are.
 */
export const homeNavigation = { id: 'home', href: '/home', family: 'home' } as const;

/** A sidebar destination: a primary page, the calendar, or one Settings page. */
export type SidebarDestinationId =
	| PrimaryNavigationItem['id']
	| 'calendar'
	| 'schedule'
	| 'members'
	| 'assistant';

export interface SidebarDestination {
	id: SidebarDestinationId;
	href: string;
	family: AppRouteFamily;
	/** Listed in the short navigation; the others wait under More features. */
	everyday: boolean;
	/** The `?tab=` values of the Settings page this opens. */
	settingsTabs?: readonly string[];
}

export type NavigationGroupId = 'publish' | 'create' | 'engage' | 'data' | 'team' | 'ai';

function primaryDestination(
	id: PrimaryNavigationItem['id'],
	everyday: boolean
): SidebarDestination {
	const item = primaryNavigation.find((candidate) => candidate.id === id)!;
	return { id, href: item.href, family: item.family, everyday };
}

function settingsDestination(
	id: 'schedule' | 'members' | 'assistant',
	everyday: boolean,
	aliases: readonly string[] = []
): SidebarDestination {
	return {
		id,
		href: `/settings?tab=${id}`,
		family: 'settings',
		everyday,
		settingsTabs: [id, ...aliases]
	};
}

/**
 * The sidebar, by what a person comes to do. Both interface modes use these
 * groups: the short navigation lists each group's everyday destinations, and
 * More features lists them all under the group's name.
 */
export const navigationGroups: readonly {
	id: NavigationGroupId;
	items: readonly SidebarDestination[];
}[] = [
	{
		id: 'publish',
		items: [
			primaryDestination('publications', true),
			{ id: 'calendar', href: '/calendar', family: 'publications', everyday: false },
			primaryDestination('accounts', true),
			settingsDestination('schedule', false)
		]
	},
	{
		id: 'create',
		items: [
			primaryDestination('media', true),
			primaryDestination('ideate', true),
			primaryDestination('studio', false),
			primaryDestination('collections', false)
		]
	},
	{ id: 'engage', items: [primaryDestination('communications', true)] },
	{
		id: 'data',
		items: [primaryDestination('analytics', true), primaryDestination('links', false)]
	},
	{
		id: 'team',
		items: [settingsDestination('members', true, ['team']), primaryDestination('review', true)]
	},
	{
		id: 'ai',
		items: [
			settingsDestination('assistant', true, ['ai-assistant', 'mcp']),
			primaryDestination('workflows', false)
		]
	}
];

const mobileNavigationOrder = ['publications', 'new', 'communications'] as const;
// Simple mode's tab bar: Home, Posts, New, Media and More. Once an account
// collects comments, Comments takes Media's place and Media moves under More.
const simpleMobileNavigationOrder = ['publications', 'new', 'media'] as const;
const simpleMobileCommentsOrder = ['publications', 'new', 'communications'] as const;

function navigationItems(ids: readonly PrimaryNavigationItem['id'][]) {
	return ids.map((id) => primaryNavigation.find((item) => item.id === id)!);
}

export const mobileNavigation = navigationItems(mobileNavigationOrder);
const simpleMobileNavigation = navigationItems(simpleMobileNavigationOrder);
const simpleMobileCommentsNavigation = navigationItems(simpleMobileCommentsOrder);

/**
 * Simple mode lists Analytics and Comments only while a connected account in
 * the Workspace has that feature on; otherwise they would open onto nothing.
 */
export type FeatureDestinations = { analytics: boolean; comments: boolean };
export const noFeatureDestinations: FeatureDestinations = { analytics: false, comments: false };

/** The destinations of the phone tab bar, between Home (simple mode) and More. */
export function mobileNavigationFor(
	mode: InterfaceMode,
	features: FeatureDestinations = noFeatureDestinations
) {
	if (mode === 'full') return mobileNavigation;
	return features.comments ? simpleMobileCommentsNavigation : simpleMobileNavigation;
}

/**
 * Whether a link click belongs to the browser (new tab, new window, download)
 * rather than to in-app navigation side effects.
 */
export function isBrowserHandledClick(event: MouseEvent): boolean {
	return (
		event.defaultPrevented ||
		event.button !== 0 ||
		event.metaKey ||
		event.ctrlKey ||
		event.shiftKey ||
		event.altKey
	);
}

/** What this server is set up for. A part that is not has no entry anywhere. */
type DeploymentFeatures = { client_reviews_enabled?: boolean; short_links_enabled?: boolean };

/** Members who decide client reviews in this Workspace see the Review destination. */
export function canReviewInWorkspace(
	workspace: ({ role: string; can_approve: boolean } & DeploymentFeatures) | null | undefined
) {
	return Boolean(
		workspace?.client_reviews_enabled && workspace.can_approve && workspace.role === 'approver'
	);
}

type NavigationWorkspace =
	| ({ role: string; can_approve: boolean; review_only_access?: boolean } & DeploymentFeatures)
	| null
	| undefined;

/**
 * An Approver in a Workspace with review-only approver access. The server answers
 * them only for review, their visible posts, notifications and settings reads,
 * so every shell surface reads this one capability instead of checking roles.
 */
export function isConfinedApprover(workspace: NavigationWorkspace): boolean {
	return Boolean(workspace?.review_only_access);
}

const confinedApproverNavigationIds: readonly PrimaryNavigationItem['id'][] = [
	'publications',
	'review'
];

/** Where a client who only reviews starts: Posts while this server has no reviews. */
function reviewStart(workspace: DeploymentFeatures): '/review' | '/publications' {
	return workspace.client_reviews_enabled ? '/review' : '/publications';
}

export type InterfaceMode = 'simple' | 'full';

const simpleNavigationIds: readonly PrimaryNavigationItem['id'][] = [
	'new',
	'publications',
	'review',
	'media',
	'accounts',
	'settings'
];

/**
 * Whether navigation lists a destination in this interface mode. Simple mode
 * keeps what publishing needs; collections appear as groups in the Media
 * Library. The other pages stay reachable by URL and from the command palette.
 */
export function isNavigationItemInMode(
	item: PrimaryNavigationItem,
	mode: InterfaceMode,
	features: FeatureDestinations = noFeatureDestinations
): boolean {
	if (mode === 'full') return true;
	if (item.id === 'analytics') return features.analytics;
	if (item.id === 'communications') return features.comments;
	return simpleNavigationIds.includes(item.id);
}

type SidebarWorkspace =
	| (Exclude<NavigationWorkspace, null | undefined> & { can_edit: boolean })
	| null
	| undefined;

function isSidebarDestinationAvailable(
	item: SidebarDestination,
	workspace: SidebarWorkspace
): boolean {
	if (isConfinedApprover(workspace)) {
		return (
			confinedApproverNavigationIds.some((id) => id === item.id) &&
			(item.id !== 'review' || canReviewInWorkspace(workspace))
		);
	}
	switch (item.id) {
		case 'review':
			return canReviewInWorkspace(workspace);
		case 'links':
			return Boolean(workspace?.short_links_enabled);
		case 'ideate':
			return Boolean(workspace?.can_edit);
		// Only an admin sets the Workspace's posting schedule.
		case 'schedule':
			return workspace?.role === 'admin';
		default:
			return true;
	}
}

/** The sidebar's groups for this member and mode, without the empty ones. */
export function sidebarNavigationGroups(mode: InterfaceMode, workspace: SidebarWorkspace) {
	return navigationGroups
		.map((group) => ({
			id: group.id,
			items: group.items.filter(
				(item) =>
					(mode === 'full' || item.everyday) && isSidebarDestinationAvailable(item, workspace)
			)
		}))
		.filter((group) => group.items.length > 0);
}

/**
 * Whether a sidebar destination is the open page. `listed` holds the
 * destinations the sidebar shows, so Posts gives the calendar up only while
 * Calendar has its own row.
 */
export function isSidebarDestinationActive(
	item: SidebarDestination,
	pathname: string,
	settingsTab: string | null,
	listed: readonly SidebarDestination[]
): boolean {
	if (item.settingsTabs) {
		return (
			isAppRouteInFamily(pathname, 'settings') &&
			settingsTab !== null &&
			item.settingsTabs.includes(settingsTab)
		);
	}
	const onCalendar = pathname === '/calendar' || pathname.startsWith('/calendar/');
	if (item.id === 'calendar') return onCalendar;
	if (item.id === 'publications' && onCalendar) {
		return !listed.some((candidate) => candidate.id === 'calendar');
	}
	return isNavigationItemActive(item, pathname);
}

/** Whether a primary destination works for the current member of this Workspace. */
export function isNavigationItemAvailable(
	item: PrimaryNavigationItem,
	workspace: NavigationWorkspace
): boolean {
	if (item.id === 'review') return canReviewInWorkspace(workspace);
	if (isConfinedApprover(workspace)) return confinedApproverNavigationIds.includes(item.id);
	return item.id !== 'links' || Boolean(workspace?.short_links_enabled);
}

const confinedApproverSettingsTabs = [
	'profile',
	'account',
	'preferences',
	'notifications',
	'security'
];
/** Whether a Settings destination works for the current member of this Workspace. */
export function isSettingsTabAvailable(workspace: NavigationWorkspace, tab: string): boolean {
	return !isConfinedApprover(workspace) || confinedApproverSettingsTabs.includes(tab);
}

const confinedApproverBlockedRoutes = ['/draft-import', '/inbox/engagement', '/inbox/messages'];

/**
 * Where a confined client goes instead of a workspace route they cannot use,
 * or null when the route works for them (or is not a workspace route).
 */
export function confinedApproverRedirect(
	workspace: NavigationWorkspace,
	pathname: string,
	settingsTab: string | null
): '/review' | '/publications' | null {
	if (!workspace || !isConfinedApprover(workspace)) return null;
	const start = reviewStart(workspace);
	if (pathname === '/calendar' || pathname.startsWith('/calendar/')) return start;
	if (isAppRouteInFamily(pathname, 'settings')) {
		return settingsTab && isSettingsTabAvailable(workspace, settingsTab) ? null : start;
	}
	const allowed = primaryNavigation.some(
		(item) =>
			confinedApproverNavigationIds.includes(item.id) && isAppRouteInFamily(pathname, item.family)
	);
	if (allowed) return null;
	// SAFETY: appRouteFamilies is a literal declared in this module, so its own keys are exactly
	// the AppRouteFamily union.
	const blocked =
		confinedApproverBlockedRoutes.some(
			(route) => pathname === route || pathname.startsWith(`${route}/`)
		) ||
		(Object.keys(appRouteFamilies) as AppRouteFamily[]).some(
			(family) => family !== 'communications' && isAppRouteInFamily(pathname, family)
		);
	return blocked ? start : null;
}

/** Where opening the app lands when the composer is not requested. */
export function appEntryPath(
	workspace:
		| ({ role: string; review_only_access?: boolean } & DeploymentFeatures)
		| null
		| undefined,
	mode: InterfaceMode = 'full'
): '/review' | '/publications' | '/home' {
	if (workspace?.role === 'approver' && workspace.client_reviews_enabled) return '/review';
	// Home is not one of the pages a client who only reviews can open.
	if (workspace?.review_only_access) return reviewStart(workspace);
	return mode === 'simple' ? homeNavigation.href : '/publications';
}

export function isNavigationItemActive(
	item: { family: AppRouteFamily },
	pathname: string
): boolean {
	// Links owns its nested routes even though older bookmarks live under Analytics.
	if (item.family === 'analytics' && isAppRouteInFamily(pathname, 'links')) return false;
	return isAppRouteInFamily(pathname, item.family);
}

export function isAppRouteInFamily(pathname: string, family: AppRouteFamily): boolean {
	return appRouteFamilies[family].some((path) =>
		path === '/' ? pathname === '/' : pathname === path || pathname.startsWith(`${path}/`)
	);
}

function isLocalEditorRoute(pathname: string): boolean {
	return isAppRouteInFamily(pathname, 'local-editors');
}

export function isEditorRoute(pathname: string): boolean {
	return (
		isLocalEditorRoute(pathname) ||
		pathname === '/image-editor' ||
		pathname.startsWith('/image-editor/')
	);
}

export function isMoreNavigationRoute(
	pathname: string,
	mode: InterfaceMode = 'full',
	features: FeatureDestinations = noFeatureDestinations
): boolean {
	return ![homeNavigation, ...mobileNavigationFor(mode, features)].some((item) =>
		isNavigationItemActive(item, pathname)
	);
}

export function isOrganizationOwnershipSettingsRoute(url: ReadonlyURL): boolean {
	return (
		url.pathname === '/settings' &&
		(url.searchParams.get('tab') === 'ownership' || url.hash === '#ownership')
	);
}
