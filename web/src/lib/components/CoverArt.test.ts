// @vitest-environment jsdom
import { render } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';

import { fallbackFeel, FEEL_LIST } from '#lib/feel';

import CoverArt from './CoverArt.svelte';

describe('CoverArt', () => {
	it('draws each of the eight with its data-feel and no external request', () => {
		for (const key of FEEL_LIST) {
			const { container } = render(CoverArt, { id: 'item-1', coverFeel: key });
			const art = container.querySelector('svg.coverart');
			expect(art).not.toBeNull();
			expect(art?.getAttribute('data-feel')).toBe(key);
			expect(art?.getAttribute('aria-hidden')).toBe('true');
			// The inner markup is shapes and gradients, not an image or a link.
			expect(container.querySelector('img')).toBeNull();
			expect(container.innerHTML).not.toContain('http');
			expect(art?.children.length).toBeGreaterThan(1);
		}
	});

	it('falls back to the seeded feel for a missing or stray key', () => {
		const { container } = render(CoverArt, { id: 'item-9', coverFeel: 'purple' });
		expect(container.querySelector('svg.coverart')?.getAttribute('data-feel')).toBe(
			fallbackFeel('item-9')
		);
		const missing = render(CoverArt, { id: 'item-9' });
		expect(missing.container.querySelector('svg.coverart')?.getAttribute('data-feel')).toBe(
			fallbackFeel('item-9')
		);
	});

	it('gives two covers on one page different gradient ids', () => {
		const one = render(CoverArt, { id: 'a', coverFeel: 'tide' });
		const two = render(CoverArt, { id: 'b', coverFeel: 'tide' });
		const ids = [...one.container.querySelectorAll('linearGradient, radialGradient')].map((n) => n.id).concat(
			[...two.container.querySelectorAll('linearGradient, radialGradient')].map((n) => n.id)
		);
		expect(ids.length).toBeGreaterThan(1);
		expect(new Set(ids).size).toBe(ids.length);
	});
});
