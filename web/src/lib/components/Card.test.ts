// @vitest-environment jsdom
import { render } from '@testing-library/svelte';
import { describe, expect, it } from 'vitest';

import type { Item } from '#lib/api';
import { fallbackFeel } from '#lib/feel';

import Card from './Card.svelte';

// Issue #49: a card with a cover shows it, a card without keeps the placeholder.
// The page cover is same-origin; the archive screenshot (phase 11) comes from R2
// through the archive route, and the card falls through cover -> screenshot ->
// painted cover so it never shows a broken image.

function item(overrides: Partial<Item> = {}): Item {
	return {
		id: 'item-1',
		url: 'https://example.test/a',
		urlOriginal: 'https://example.test/a',
		title: 'A page',
		note: '',
		summary: '',
		kind: 'article',
		kindSource: 'rule',
		source: 'app',
		state: 'ready',
		createdAt: '2026-11-24T12:00:00Z',
		savedAt: '2026-11-24T12:00:00Z',
		updatedAt: '2026-11-24T12:00:00Z',
		...overrides
	};
}

describe('Card', () => {
	it('shows the proxied page image when the item has one', () => {
		const { container } = render(Card, { item: item({ cover: '0123456789abcdef' }) });

		const image = container.querySelector('img.coverimg');
		expect(image).not.toBeNull();
		// The version is in the URL, so a re-enrichment that changes the image is a
		// different request rather than a year-old cached copy (pi-review on #61).
		expect(image?.getAttribute('src')).toBe('/api/items/item-1/cover?v=0123456789abcdef&size=card');
		// Same-origin, and the attributes the issue asks for: lazy, decoded off
		// the main thread, and explicit dimensions so a late load does not reflow.
		expect(image?.getAttribute('width')).toBe('640');
		expect(image?.getAttribute('height')).toBe('400');
		expect(image?.getAttribute('loading')).toBe('lazy');
		expect(image?.getAttribute('decoding')).toBe('async');

		// The real cover paints over the art; no painted cover is drawn under it.
		expect(container.querySelector('.kindmark')).toBeNull();
		expect(container.querySelector('svg.coverart')).toBeNull();
	});

	it('draws a painted cover for an item with no cover, never a kind glyph', () => {
		const { container } = render(Card, { item: item() });

		expect(container.querySelector('img.coverimg')).toBeNull();
		expect(container.querySelector('.kindmark')).toBeNull();
		const art = container.querySelector('svg.coverart');
		expect(art).not.toBeNull();
		expect(art?.getAttribute('aria-hidden')).toBe('true');
		// No stored pick: the seeded fallback draws, and the same id draws the same feel.
		expect(art?.getAttribute('data-feel')).toBe(fallbackFeel('item-1'));
	});

	it('draws the model pick when the item has one, and the fallback for a stray value', () => {
		const stored = render(Card, { item: item({ coverFeel: 'lamp' }) });
		expect(stored.container.querySelector('svg.coverart')?.getAttribute('data-feel')).toBe('lamp');

		const stray = render(Card, { item: item({ coverFeel: 'purple' }) });
		expect(stray.container.querySelector('svg.coverart')?.getAttribute('data-feel')).toBe(
			fallbackFeel('item-1')
		);
	});

	// Issue #76: a save the page refused is filed, not failed, so the card says
	// why it is thin instead of looking like a broken fetch.
	it('badges a walled save', () => {
		const { container } = render(Card, { item: item({ walled: true }) });

		expect(container.querySelector('.flag')?.textContent?.trim()).toBe('Walled');
		expect(container.querySelector('h3')?.textContent).toBe('A page');
	});

	it('badges a dead link', () => {
		const { container } = render(Card, { item: item({ linkStatus: 'dead' }) });

		expect(container.querySelector('.flag')?.textContent?.trim()).toBe('Link dead');
	});

	it('badges a paywalled teaser in amber and a check error more quietly', () => {
		const paywall = render(Card, { item: item({ paywalled: true }) });
		expect(paywall.container.querySelector('.flag')?.textContent?.trim()).toBe('Paywalled');
		expect(paywall.container.querySelector('.flag')?.getAttribute('data-badge')).toBe('paywalled');

		const failed = render(Card, { item: item({ linkStatus: 'error' }) });
		const flag = failed.container.querySelector('.flag');
		expect(flag?.textContent?.trim()).toBe("Couldn't check");
		expect(flag?.classList.contains('error')).toBe(true);
	});

	it('prefers the dead badge over paywalled and the other thin-save flags', () => {
		const { container } = render(Card, {
			item: item({ linkStatus: 'dead', paywalled: true, noText: true })
		});
		expect(container.querySelector('.flag')?.textContent?.trim()).toBe('Link dead');
	});

	// Issue #74: a document with no text layer, and a body past its cap, are
	// both filed rather than failed — and the card says which kind of thin.
	it('badges a document with no text layer', () => {
		const { container } = render(Card, { item: item({ noText: true }) });

		expect(container.querySelector('.flag')?.textContent?.trim()).toBe('No text');
	});

	it('badges a body over its cap', () => {
		const { container } = render(Card, { item: item({ tooLarge: true }) });

		expect(container.querySelector('.flag')?.textContent?.trim()).toBe('Too large');
	});

	it('says nothing when the page was readable', () => {
		const { container } = render(Card, { item: item() });

		expect(container.querySelector('.flag')).toBeNull();
	});

	it('shows the archive screenshot when the item has no page cover', () => {
		const { container } = render(Card, { item: item({ hasScreenshot: true }) });
		const image = container.querySelector('img.coverimg');
		expect(image).not.toBeNull();
		expect(image?.getAttribute('src')).toBe('/api/items/item-1/archive/screenshot');
		expect(image?.getAttribute('loading')).toBe('lazy');
		expect(container.querySelector('svg.coverart')).toBeNull();
	});

	it('prefers the page cover, falls back to the screenshot, then the painted cover', async () => {
		const { container } = render(Card, {
			item: item({ cover: '0123456789abcdef', hasScreenshot: true })
		});
		let image = container.querySelector('img.coverimg');
		expect(image?.getAttribute('src')).toBe('/api/items/item-1/cover?v=0123456789abcdef&size=card');

		image?.dispatchEvent(new Event('error'));
		await Promise.resolve();
		image = container.querySelector('img.coverimg');
		expect(image?.getAttribute('src')).toBe('/api/items/item-1/archive/screenshot');
		expect(container.querySelector('svg.coverart')).toBeNull();

		image?.dispatchEvent(new Event('error'));
		await Promise.resolve();
		expect(container.querySelector('img.coverimg')).toBeNull();
		expect(container.querySelector('svg.coverart')).not.toBeNull();
	});

	it('does not show the archive screenshot when the person chose the painted cover', () => {
		const { container } = render(Card, {
			item: item({ hasScreenshot: true, coverSource: 'none' })
		});
		expect(container.querySelector('img.coverimg')).toBeNull();
		expect(container.querySelector('svg.coverart')).not.toBeNull();
	});

	it('falls back to the painted cover when the screenshot fails to load', async () => {
		const { container } = render(Card, { item: item({ hasScreenshot: true }) });
		const image = container.querySelector('img.coverimg');
		expect(image).not.toBeNull();
		image?.dispatchEvent(new Event('error'));
		await Promise.resolve();
		expect(container.querySelector('img.coverimg')).toBeNull();
		expect(container.querySelector('svg.coverart')).not.toBeNull();
	});

	it('falls back to the placeholder when the image fails to load', async () => {
		const { container } = render(Card, { item: item({ cover: '0123456789abcdef' }) });
		const image = container.querySelector('img.coverimg');
		expect(image).not.toBeNull();

		image?.dispatchEvent(new Event('error'));
		await Promise.resolve();

		// The card is still a card: no broken-image box, the painted cover returns.
		expect(container.querySelector('.cover')).not.toBeNull();
		expect(container.querySelector('img.coverimg')).toBeNull();
		expect(container.querySelector('.kindmark')).toBeNull();
		expect(container.querySelector('svg.coverart')).not.toBeNull();
	});
});
