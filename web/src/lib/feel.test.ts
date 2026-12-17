import { describe, expect, it } from 'vitest';

import { feelFor, fallbackFeel, FEEL_LIST, FEELS, isFeel } from './feel';

// plans/15-something-to-look-at.md: the eight keys are one closed set, the
// stored pick wins, and the seeded fallback spreads flat (the art.test.ts
// precedent, because the first hash here was not flat).
describe('the eight cover feels', () => {
	it('lists exactly the eight keys', () => {
		expect(FEEL_LIST.join(' ')).toBe('ember tide moss dusk paper lamp storm clay');
		expect(FEELS).toHaveLength(8);
		for (const feel of FEELS) {
			expect(feel.name.length).toBeGreaterThan(2);
			expect(feel.why.length).toBeGreaterThan(10);
		}
	});

	it('treats only the eight as feels', () => {
		expect(isFeel('tide')).toBe(true);
		for (const bad of ['', 'purple', 'TIDE', 'unknown', null, undefined, 7]) {
			expect(isFeel(bad)).toBe(false);
		}
	});

	it('prefers a stored pick and falls back on anything else', () => {
		expect(feelFor({ id: 'item-1', coverFeel: 'clay' })).toBe('clay');
		expect(feelFor({ id: 'item-1', coverFeel: 'purple' })).toBe(fallbackFeel('item-1'));
		expect(feelFor({ id: 'item-1' })).toBe(fallbackFeel('item-1'));
		expect(feelFor({ id: 'item-1', coverFeel: '' })).toBe(fallbackFeel('item-1'));
	});

	it('is deterministic per id', () => {
		expect(fallbackFeel('item-42')).toBe(fallbackFeel('item-42'));
		expect(fallbackFeel('n17300000000')).toBe(fallbackFeel('n17300000000'));
	});

	// FNV-1a spread over 5000 ids: chi-square far under the 14.07 critical
	// value at 7 degrees of freedom (p = 0.05), so a skewed hash fails here.
	it('spreads the seeded fallback flat across the eight', () => {
		const counts = new Map<string, number>();
		const total = 5000;
		for (let i = 0; i < total; i++) {
			const key = fallbackFeel(`item-${i}`);
			counts.set(key, (counts.get(key) ?? 0) + 1);
		}
		expect(counts.size).toBe(8);
		const expected = total / 8;
		let chi = 0;
		for (const key of FEEL_LIST) chi += (counts.get(key)! - expected) ** 2 / expected;
		expect(chi).toBeLessThan(14.07);

		// Timestamp-shaped ids too: the shape that broke the first hash.
		const shaped = new Map<string, number>();
		for (let i = 0; i < 5000; i++) {
			const key = fallbackFeel(`n17300000000${i}`);
			shaped.set(key, (shaped.get(key) ?? 0) + 1);
		}
		let chiShaped = 0;
		for (const key of FEEL_LIST) chiShaped += (shaped.get(key)! - expected) ** 2 / expected;
		expect(chiShaped).toBeLessThan(14.07);
	});
});
