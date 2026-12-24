import { expect, it } from 'vitest';
import { publicationHistorySummary } from './publication-history-summary';

it('says in plain words what happened to a post', () => {
	expect(publicationHistorySummary('Published to provider')).toBe('Published on the platform');
	expect(publicationHistorySummary('Provider delivery failed')).toBe(
		'Sending to the platform failed'
	);
	expect(publicationHistorySummary('A step added later')).toBe('A step added later');
});
