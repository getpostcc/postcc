import { describe, expect, it } from 'vitest';
import { sessionLabel } from './session-label.ts';

const chromeOnWindows =
	'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/143.0.0.0 Safari/537.36';

describe('session label', () => {
	it('names the phone app and its version instead of a browser', () => {
		expect(
			sessionLabel({ client: 'ios', app_version: '1.2.0', user_agent: 'PostCC/7 CFNetwork/3860' })
		).toBe('PostCC 1.2.0 on iPhone');
		expect(sessionLabel({ client: 'android', user_agent: 'okhttp/5.0' })).toBe('PostCC on Android');
	});

	it('keeps naming browsers by their user agent', () => {
		expect(sessionLabel({ client: 'web', user_agent: chromeOnWindows })).toBe('Chrome on Windows');
		expect(sessionLabel({ user_agent: ' ' })).toBe('Unknown browser');
	});
});
