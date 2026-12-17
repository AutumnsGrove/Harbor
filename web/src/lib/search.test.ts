import { describe, expect, it } from 'vitest';
import { daysAgoDate, searchQueryString } from '#lib/search';

describe('searchQueryString', () => {
	it('writes only the provided filters', () => {
		expect(searchQueryString(' archi ', {})).toBe('q=archi');
		expect(searchQueryString('rust', { kinds: ['article', 'recipe'], tags: ['rust', ' '], limit: 20 })).toBe(
			'q=rust&kinds=article%2Crecipe&tags=rust&limit=20'
		);
	});
	it('writes tag and source filters', () => {
		expect(searchQueryString('rust', { tags: ['rust'], sources: ['import', 'app'] })).toBe(
			'q=rust&tags=rust&sources=import%2Capp'
		);
	});
	it('encodes spaces and dates', () => {
		expect(searchQueryString('two words', { after: '2026-01-01', before: '2026-12-31' })).toBe(
			'q=two+words&after=2026-01-01&before=2026-12-31'
		);
	});
});

describe('daysAgoDate', () => {
	it('returns a local YYYY-MM-DD date', () => {
		const now = new Date(2026, 11, 16, 12, 0, 0);
		expect(daysAgoDate(90, now)).toBe('2026-09-17');
		expect(daysAgoDate(1, new Date(2026, 0, 1, 9, 0, 0))).toBe('2025-12-31');
	});
});
