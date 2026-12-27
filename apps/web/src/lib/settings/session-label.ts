import { PRODUCT_NAME } from '@openpost/query-catalog';
import { m } from '#lib/paraglide/messages.js';
import type { AuthSessionSummary } from '#lib/settings/settings-data.ts';

/** Names a signed-in device: a browser, or the phone app and its version. */
export function sessionLabel(
	session: Pick<AuthSessionSummary, 'user_agent' | 'client' | 'app_version'>
): string {
	const userAgent = session.user_agent.trim();
	if (session.client === 'ios' || session.client === 'android') {
		return m.settings_browser_on_device({
			browser: [PRODUCT_NAME, session.app_version].filter(Boolean).join(' '),
			device: session.client === 'android' ? 'Android' : /iPad/.test(userAgent) ? 'iPad' : 'iPhone'
		});
	}
	if (!userAgent) return m.settings_unknown_browser();
	return m.settings_browser_on_device({
		browser: browserName(userAgent),
		device: deviceName(userAgent)
	});
}

function browserName(userAgent: string): string {
	if (/Edg\//.test(userAgent)) return 'Edge';
	if (/OPR\//.test(userAgent) || /Opera\//.test(userAgent)) return 'Opera';
	if (/Firefox\//.test(userAgent)) return 'Firefox';
	if (/CriOS\//.test(userAgent)) return 'Chrome';
	if (/Chrome\//.test(userAgent) || /Chromium\//.test(userAgent)) return 'Chrome';
	if (/Safari\//.test(userAgent)) return 'Safari';
	return m.settings_browser();
}

function deviceName(userAgent: string): string {
	if (/iPad/.test(userAgent)) return 'iPad';
	if (/iPhone/.test(userAgent)) return 'iPhone';
	if (/Android/.test(userAgent))
		return /Mobile/.test(userAgent) ? m.settings_android_phone() : m.settings_android_tablet();
	if (/Macintosh|Mac OS X/.test(userAgent)) return 'MacBook';
	if (/Windows NT/.test(userAgent)) return 'Windows';
	if (/Linux/.test(userAgent)) return 'Linux';
	return m.settings_device();
}
