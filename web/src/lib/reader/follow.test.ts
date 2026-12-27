import { describe, expect, it } from 'vitest';

import { followScroll } from './follow';

describe('followScroll', () => {
	it('leaves a word in the comfortable band alone', () => {
		// 768px viewport: the band is 291.8 to 476.2.
		expect(followScroll({ top: 300, height: 20 }, 768)).toBeNull();
		expect(followScroll({ top: 450, height: 20 }, 768)).toBeNull();
	});

	it('centres a word that drifts below the band', () => {
		const move = followScroll({ top: 600, height: 20 }, 768);
		expect(move).not.toBeNull();
		expect(move!.top).toBeCloseTo(610 - 384, 5);
		expect(move!.instant).toBe(false);
	});

	it('centres a word that drifts above the band', () => {
		const move = followScroll({ top: 100, height: 20 }, 768);
		expect(move).not.toBeNull();
		expect(move!.top).toBeCloseTo(110 - 384, 5);
		expect(move!.instant).toBe(false);
	});

	it('jumps rather than animates when the word is screens away', () => {
		const move = followScroll({ top: 3000, height: 20 }, 768);
		expect(move).not.toBeNull();
		expect(move!.instant).toBe(true);
	});

	it('does nothing without a measurable word or a viewport', () => {
		expect(followScroll({ top: 600, height: 0 }, 768)).toBeNull();
		expect(followScroll({ top: 600, height: 20 }, 0)).toBeNull();
		expect(followScroll({ top: Number.NaN, height: 20 }, 768)).toBeNull();
	});
});
