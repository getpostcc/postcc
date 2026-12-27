import { planCatalog } from '@openpost/plan-catalog';
import type { components } from '#lib/api/types.js';

export interface TimezoneOption {
	group: string;
	value: string;
	label: string;
}

/** Zone labels per locale, built once from the whole list so duplicates can be told apart. */
const timezoneLabels = new Map<string, Map<string, string>>();

function isEnglish(locale?: string): boolean {
	return !locale || locale.toLowerCase().startsWith('en');
}

function timezonePlace(value: string): string {
	return value.includes('/')
		? value
				.slice(value.indexOf('/') + 1)
				.replaceAll('_', ' ')
				.replaceAll('/', ' / ')
		: value;
}

function timezoneName(value: string, locale?: string): string {
	try {
		return (
			new Intl.DateTimeFormat(locale, { timeZone: value, timeZoneName: 'longGeneric' })
				.formatToParts(Date.now())
				.find((part) => part.type === 'timeZoneName')?.value ?? ''
		);
	} catch {
		return '';
	}
}

/**
 * English names a zone by its city, then its time: "Lisbon (Western European
 * Time)". Other languages lead with the translated time name, "台北标准时间",
 * because the city comes only in English; the city is added only when two zones
 * would otherwise read the same.
 */
function timezoneLabelsFor(zones: string[], locale?: string): Map<string, string> {
	const key = `${locale ?? ''}|${zones.length}`;
	const cached = timezoneLabels.get(key);
	if (cached && zones.every((zone) => cached.has(zone))) return cached;
	const labels = new Map<string, string>();
	const english = isEnglish(locale);
	const names = new Map(zones.map((zone) => [zone, timezoneName(zone, locale)]));
	const uses = new Map<string, number>();
	for (const name of names.values()) if (name) uses.set(name, (uses.get(name) ?? 0) + 1);
	const wide = locale?.toLowerCase().startsWith('zh') || locale?.toLowerCase().startsWith('ja');
	for (const zone of zones) {
		const place = timezonePlace(zone);
		const name = names.get(zone) ?? '';
		if (zone === 'UTC' || !name || name === place) labels.set(zone, place);
		else if (english) labels.set(zone, `${place} (${name})`);
		else if ((uses.get(name) ?? 0) > 1)
			labels.set(zone, wide ? `${name}（${place}）` : `${name} (${place})`);
		else labels.set(zone, name);
	}
	timezoneLabels.set(key, labels);
	return labels;
}

function supportedTimezones(): string[] {
	try {
		return Intl.supportedValuesOf('timeZone');
	} catch {
		return [];
	}
}

function timezoneLabel(value: string, locale?: string): string {
	const zones = supportedTimezones();
	return timezoneLabelsFor(zones.includes(value) ? zones : [...zones, value], locale).get(value)!;
}

function canonicalTimezone(value: string): string {
	try {
		return new Intl.DateTimeFormat('en', { timeZone: value }).resolvedOptions().timeZone;
	} catch {
		return value;
	}
}

/**
 * Lists every IANA zone the browser supports, grouped by region. The server accepts any IANA
 * zone, so a fixed list would hide valid choices. Engines may list an alias of the stored zone
 * (for example Asia/Calcutta for Asia/Kolkata); the stored value replaces that alias so it stays
 * selected, and an unknown stored value is kept as its own option.
 */
export function timezoneOptions(current = '', locale?: string): TimezoneOption[] {
	let zones = supportedTimezones();
	if (current && !zones.includes(current)) {
		const alias = canonicalTimezone(current);
		const index = zones.indexOf(alias);
		zones = [...zones];
		if (index >= 0) zones[index] = current;
		else zones.push(current);
	}
	const values = [...new Set(['UTC', ...zones])];
	const labels = timezoneLabelsFor(values, locale);
	return values.map((value) => ({
		group: value.includes('/') ? value.slice(0, value.indexOf('/')) : 'UTC',
		value,
		label: labels.get(value)!
	}));
}

export type APITokenScope = NonNullable<components['schemas']['CreateAPITokenInputBody']['scope']>;

export const apiTokenScopeOptions = [
	'api:read',
	'api:write',
	'mcp:read',
	'mcp:full',
	'cli:full'
] as const satisfies readonly APITokenScope[];
const apiTokenScopes = new Set<string>(apiTokenScopeOptions);

export function isAPITokenScope(value: string): value is APITokenScope {
	return apiTokenScopes.has(value);
}

export type APITokenExpiryPreset = '30' | '90' | '365' | 'never' | 'custom';

const dayMilliseconds = 24 * 60 * 60 * 1000;

export function apiTokenCustomExpiryMin(now = new Date()) {
	return new Date(now.getTime() + dayMilliseconds).toISOString().slice(0, 10);
}

export function apiTokenCustomExpiryMax(now = new Date()) {
	// Custom dates are submitted at the end of the selected UTC day. Keeping
	// the picker one day inside the server's 365-day limit makes its last
	// selectable date valid at every time of day. The exact 365-day preset
	// remains available separately.
	return new Date(now.getTime() + 364 * dayMilliseconds).toISOString().slice(0, 10);
}

type APITokenExpiryRequest = { expires_at: string } | { never_expires: true };

export function apiTokenExpiryRequest(
	preset: APITokenExpiryPreset,
	customExpiry: string,
	now = new Date()
): APITokenExpiryRequest | null {
	if (preset === 'never') return { never_expires: true };
	if (preset === 'custom') {
		if (!customExpiry) return null;
		return { expires_at: new Date(`${customExpiry}T23:59:59.000Z`).toISOString() };
	}
	return {
		expires_at: new Date(now.getTime() + Number(preset) * dayMilliseconds).toISOString()
	};
}

type UsernameProblem = 'length' | 'pattern' | 'reserved';

const RESERVED_USERNAMES = new Set([
	'admin',
	'api',
	'app',
	'auth',
	'login',
	'openpost',
	'register',
	'settings',
	'support',
	'www'
]);

/**
 * The server's username rules (`internal/usernames`), checked before saving so
 * the problem shows under the field. The server lowercases and drops a leading
 * `@` first, so neither counts against the user.
 */
export function usernameProblem(value: string): UsernameProblem | null {
	const username = value.trim().replace(/^@/, '').toLowerCase();
	if (username.length < 3 || username.length > 30) return 'length';
	if (!/^[a-z0-9](?:[a-z0-9_-]*[a-z0-9])?$/.test(username)) return 'pattern';
	if (RESERVED_USERNAMES.has(username)) return 'reserved';
	return null;
}

export function buildProfileUpdateBody(input: {
	displayName: string;
	username: string;
	publicProfilesAvailable: boolean | null;
	publicProfileEnabled: boolean;
	publicProfileVisibleFields: string[];
}) {
	const body: components['schemas']['UpdateProfileInputBody'] = {
		display_name: input.displayName,
		username: input.username
	};
	if (input.publicProfilesAvailable === true) {
		body.public_profile_enabled = input.publicProfileEnabled;
		body.public_profile_visible_fields = input.publicProfileVisibleFields;
	}
	return body;
}

export const billingPlans = planCatalog.plans.map((plan) => ({
	id: plan.id,
	monthlyPriceUSD: plan.monthly_price_usd,
	annualPriceUSD: plan.annual_price_usd,
	workspaces: plan.limits.workspaces,
	featured: plan.featured,
	limits: [
		{ kind: 'social_accounts', count: plan.limits.social_accounts },
		plan.limits.scheduled_posts_monthly === undefined
			? { kind: 'unlimited_posts', count: 0 }
			: { kind: 'scheduled_posts_monthly', count: plan.limits.scheduled_posts_monthly },
		{ kind: 'media_gb', count: plan.limits.media_bytes_stored / 1_000_000_000 },
		{ kind: 'included_seats', count: plan.limits.team_members }
	] as const
}));

export type SecurityStatus = components['schemas']['SecurityStatusOutputBody'];

export interface OIDCIdentitySummary {
	id: string;
	provider_id: string;
	provider_name: string;
	linked_email?: string;
	linked_name?: string;
	active: boolean;
	created_at: string;
	last_login_at?: string;
}

export function activeReauthProviderID(identities: OIDCIdentitySummary[]): string {
	return identities.find((identity) => identity.active)?.provider_id ?? '';
}

export interface OIDCProviderSummary {
	id: string;
	name: string;
	kind: 'oauth' | 'sso';
	organization?: string;
	start_url: string;
}

export interface AuthSessionSummary {
	id: string;
	user_agent: string;
	device_name?: string;
	client?: 'web' | 'ios' | 'android';
	app_version?: string;
	ip_address: string;
	current: boolean;
	expires_at: string;
	last_used_at: string;
	created_at: string;
}

export interface EmailChangeSummary {
	id: string;
	new_email: string;
	expires_at: string;
	sent_at?: string;
}

export interface APITokenSummary {
	id: string;
	name: string;
	token_prefix: string;
	scope: string;
	workspace_id?: string;
	expires_at?: string | null;
	last_used_at?: string | null;
	revoked_at?: string | null;
	created_at: string;
	status: 'active' | 'expired' | 'revoked';
}

export interface MCPActivityItem {
	id: string;
	workspace_id?: string;
	client_id?: string;
	client_name?: string;
	client_scope?: string;
	client_token_prefix?: string;
	tool_name: string;
	status: string;
	error_message?: string;
	duration_ms: number;
	created_at: string;
}

export type ProviderCostSummary = components['schemas']['ProviderCostSummary'];

export interface BillingStatus {
	organization_id: string;
	workspace_id: string;
	provider?: string;
	billing_contact_email?: string;
	status: string;
	plan_id?: string;
	/** How often the subscription is billed, when its price is one of the plans'. */
	billing_period?: 'monthly' | 'annual';
	/** The add-on the subscribed plan offers and the units held. */
	add_on?: {
		key: 'account' | 'member';
		quantity: number;
		max_quantity: number;
		available: boolean;
	};
	current_period_end?: string;
	can_manage_billing: boolean;
	access_restricted: boolean;
	past_due_since?: string;
	cancel_at_period_end: boolean;
	limits?: Record<string, number>;
	usage?: Record<string, number>;
	period_start?: string;
	provider_costs: ProviderCostSummary[] | null;
}

export interface TeamMember {
	user_id: string;
	email: string;
	display_name?: string;
	avatar_url?: string;
	role: string;
	status: 'active' | 'inactive';
	created_at: string;
	updated_at: string;
	deactivated_at?: string;
}

export type WorkspaceInvitation = components['schemas']['WorkspaceInvitationResponse'];

export interface WorkspaceTeam {
	members: TeamMember[];
	invitations: WorkspaceInvitation[];
	current_seats: number;
	can_manage: boolean;
}

export interface WorkspaceAccessAuditEvent {
	id: string;
	workspace_id: string;
	actor_user_id?: string;
	subject_user_id?: string;
	invitation_id?: string;
	subject_email?: string;
	action: string;
	previous_role?: string;
	role?: string;
	previous_status?: string;
	status?: string;
	created_at: string;
}

export interface PostingSchedule {
	id: string;
	workspace_id: string;
	utc_hour: number;
	utc_minute: number;
	day_of_week: number;
	local_hour: number;
	local_minute: number;
	local_day_of_week: number;
	label?: string;
	is_active: boolean;
	created_at: string;
}

export interface ScheduleRow {
	key: string;
	local_hour: number;
	local_minute: number;
	label: string;
	days: Record<number, PostingSchedule | undefined>;
}

export function getTimezoneLabel(value: string, locale?: string): string {
	return value === 'UTC' ? value : timezoneLabel(value, locale);
}
