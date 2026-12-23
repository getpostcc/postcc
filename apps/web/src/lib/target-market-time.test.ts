import { describe, expect, it } from 'vitest';
import { targetMarketTime } from './target-market-time';

describe('target market time', () => {
	it('reads 9:00 in Shanghai as the previous evening in Los Angeles', () => {
		// 2026-12-20 09:00 in Shanghai (UTC+8) is 2026-12-19 17:00 in Los Angeles (UTC-8).
		expect(
			targetMarketTime('2026-12-20T01:00:00Z', 'America/Los_Angeles', 'Asia/Shanghai', 'en-US')
		).toEqual({ zone: 'Pacific Time', time: 'Dec 19, 5:00 PM' });
	});

	it('says nothing without a separate, valid target', () => {
		expect(targetMarketTime('2026-12-20T01:00:00Z', '', 'Asia/Shanghai', 'en-US')).toBe(undefined);
		expect(
			targetMarketTime('2026-12-20T01:00:00Z', 'Asia/Shanghai', 'Asia/Shanghai', 'en-US')
		).toBe(undefined);
		expect(targetMarketTime('2026-12-20T01:00:00Z', 'Mars/Olympus', 'UTC', 'en-US')).toBe(
			undefined
		);
		expect(targetMarketTime('soon', 'America/Los_Angeles', 'UTC', 'en-US')).toBe(undefined);
	});
});
