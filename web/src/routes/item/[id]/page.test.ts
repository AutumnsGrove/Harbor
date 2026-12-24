// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Highlight, Item } from '#lib/api';

import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'item-1' } } }));
vi.mock('$app/navigation', () => ({ goto: vi.fn() }));

function itemFixture(overrides: Partial<Item> = {}): Item {
	return {
		id: 'item-1',
		url: 'https://example.test/harbor',
		urlOriginal: 'https://example.test/harbor',
		title: 'The Harbor at Dusk',
		note: '',
		summary: 'A quiet piece about the dock.',
		kind: 'article',
		kindSource: 'ai',
		source: 'app',
		state: 'ready',
		createdAt: '2026-12-17T10:00:00Z',
		savedAt: '2026-12-17T10:00:00Z',
		updatedAt: '2026-12-17T10:00:00Z',
		...overrides
	};
}

function highlightFixture(overrides: Partial<Highlight> = {}): Highlight {
	return {
		id: 'h1',
		itemId: 'item-1',
		quote: 'the lamp is lit.',
		note: 'the good line',
		color: 'amber',
		detached: false,
		start: 39,
		end: 55,
		createdAt: '2026-12-17T10:00:00Z',
		...overrides
	};
}

function stubFetch(item: Item, highlights: Highlight[]) {
	const calls: Array<{ path: string; method: string; body?: unknown }> = [];
	vi.stubGlobal(
		'fetch',
		vi.fn(async (path: string, init?: RequestInit) => {
			const method = init?.method ?? 'GET';
			const body = init?.body ? JSON.parse(String(init.body)) : undefined;
			calls.push({ path, method, body });
			const json = (value: unknown) =>
				new Response(JSON.stringify(value), { status: 200, headers: { 'content-type': 'application/json' } });
			if (path === '/api/items/item-1') return json({ item });
			if (path === '/api/items/item-1/related') return json({ items: [] });
			if (path === '/api/items/item-1/highlights') return json({ highlights });
			if (path === '/api/items/item-1/retry' && method === 'POST') {
				return json({ item: { ...item, state: 'queued' } });
			}
			if (path === '/api/notes/preview' && method === 'POST') {
				const note = (body as { note: string }).note;
				// An empty note renders empty, like the real sanitiser does.
				return json({ html: note ? `<p>rendered:${note}</p>` : '' });
			}
			if (path.startsWith('/api/highlights/') && method === 'DELETE') {
				return new Response(null, { status: 204 });
			}
			throw new Error(`unexpected fetch ${method} ${path}`);
		})
	);
	return calls;
}

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

describe('item page highlights', () => {
	it('offers Read for an article whose text was extracted', async () => {
		stubFetch(itemFixture({ readable: true }), []);
		render(Page);
		const read = await screen.findByRole('link', { name: /Read/ });
		expect(read.getAttribute('href')).toBe('/reader/item-1');
	});

	it('links to the archive viewer when an archive exists', async () => {
		stubFetch(itemFixture({ readable: true, archive: { html: true, screenshot: true, pdf: false } }), []);
		render(Page);
		const archive = await screen.findByRole('link', { name: /Archive/ });
		expect(archive.getAttribute('href')).toBe('/archive/item-1');
	});

	it('badges a dead link with the date its archive was made', async () => {
		stubFetch(
			itemFixture({
				linkStatus: 'dead',
				archive: { html: true, screenshot: true, pdf: false, updatedAt: '2026-12-20T10:00:00Z' }
			}),
			[]
		);
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('[data-badge="dead"]')).not.toBeNull());
		expect(container.querySelector('[data-badge="dead"]')?.textContent).toContain('Link dead');
		const archived = container.querySelector('.archived-on')?.textContent ?? '';
		expect(archived.toLowerCase()).toContain('archived on');
		expect(archived).toContain('2026');
	});

	it('badges a paywalled teaser and shows a quieter error badge when a check fails', async () => {
		stubFetch(itemFixture({ paywalled: true }), []);
		const first = render(Page);
		await waitFor(() => expect(first.container.querySelector('[data-badge="paywalled"]')).not.toBeNull());
		expect(first.container.querySelector('[data-badge="paywalled"]')?.textContent).toContain('Paywalled');

		cleanup();
		stubFetch(itemFixture({ linkStatus: 'error' }), []);
		const second = render(Page);
		await waitFor(() => expect(second.container.querySelector('[data-badge="error"]')).not.toBeNull());
		const errorBadge = second.container.querySelector('[data-badge="error"]');
		expect(errorBadge?.textContent).toContain("Couldn't check");
		expect(errorBadge?.classList.contains('error')).toBe(true);
	});

	it('does not offer Read for an item with no reader', async () => {
		stubFetch(itemFixture({ readable: false }), []);
		render(Page);
		await screen.findByRole('heading', { name: 'The Harbor at Dusk' }).catch(() => undefined);
		await waitFor(() => expect(screen.queryByRole('link', { name: /Read/ })).toBeNull());
	});

	it('explains a video filed from its public listing and offers Try again', async () => {
		const calls = stubFetch(
			itemFixture({ kind: 'video', walled: true, summary: '' }),
			[]
		);
		render(Page);
		const callout = await screen.findByText(/would not serve the video’s page/);
		expect(callout.textContent).toContain('no summary or tags');
		expect(callout.textContent).toContain('title is kept');
		const retry = screen.getByRole('button', { name: /Try again/ });
		await fireEvent.click(retry);
		await waitFor(() =>
			expect(calls.some((c) => c.path === '/api/items/item-1/retry' && c.method === 'POST')).toBe(
				true
			)
		);
	});

	it('lists the highlights and links each to the reader', async () => {
		stubFetch(itemFixture({ readable: true }), [highlightFixture()]);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('the good line'));
		const link = container.querySelector('a.hl-row');
		expect(link?.getAttribute('href')).toBe('/reader/item-1');
		expect(link?.textContent).toContain('the lamp is lit.');
		expect(link?.textContent).toContain('Amber highlight');
		expect(link?.querySelector('.hl-dot.hl-amber')).toBeTruthy();
	});

	it('toggles the note preview through the server sanitiser for the unsaved note', async () => {
		const calls = stubFetch(itemFixture({ note: 'A **bold** note' }), []);
		render(Page);
		const toggle = await screen.findByRole('button', { name: 'Preview' });
		await fireEvent.click(toggle);

		await waitFor(() => expect(calls.some((c) => c.path === '/api/notes/preview')).toBe(true));
		const post = calls.find((c) => c.path === '/api/notes/preview')!;
		expect(post.method).toBe('POST');
		expect(post.body).toEqual({ note: 'A **bold** note' });

		const preview = await screen.findByRole('region', { name: 'Note preview' });
		// Wait for the render to land: the panel exists (showing "Rendering…")
		// before the response sets the HTML.
		await waitFor(() => expect(preview.textContent).toContain('rendered:A **bold** note'));
		expect(screen.queryByLabelText('Your note')).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: 'Write' }));
		expect(screen.queryByRole('region', { name: 'Note preview' })).toBeNull();
		expect((screen.getByLabelText('Your note') as HTMLTextAreaElement).value).toBe('A **bold** note');
	});

	it('says there is nothing to preview for an empty note', async () => {
		const calls = stubFetch(itemFixture({ note: '' }), []);
		render(Page);
		await fireEvent.click(await screen.findByRole('button', { name: 'Preview' }));
		await waitFor(() => expect(calls.some((c) => c.path === '/api/notes/preview')).toBe(true));
		await waitFor(() =>
			expect(screen.getByRole('region', { name: 'Note preview' }).textContent).toContain('Nothing to preview yet.')
		);
	});

	it('lists an imported highlight without a span and without inventing a colour', async () => {
		stubFetch(itemFixture({ readable: true }), [
			highlightFixture({ id: 'h3', quote: 'kept from raindrop', note: '', imported: true, start: undefined, end: undefined })
		]);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('kept from raindrop'));
		expect(container.textContent).toContain('Kept from your import');
		expect(container.textContent).not.toContain('Amber highlight');
		expect(container.querySelector('.hl-dot.hl-imported')).not.toBeNull();
	});

	it('shows detached highlights with their reason and deletes after confirming', async () => {
		const calls = stubFetch(itemFixture({ readable: true }), [
			highlightFixture({ id: 'h2', quote: 'a line that is gone', detached: true, reason: 'the original text is gone' })
		]);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain("Couldn't place these"));
		expect(container.textContent).toContain('the original text is gone');
		expect(container.textContent).toContain('Amber highlight');

		await fireEvent.click(screen.getByRole('button', { name: 'Delete highlight: a line that is gone' }));
		expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
		const confirm = container.querySelector('.hl-confirm .btn.danger') as HTMLElement;
		await fireEvent.click(confirm);
		await waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
		expect(calls.find((c) => c.method === 'DELETE')!.path).toBe('/api/highlights/h2');
		await waitFor(() => expect(container.textContent).not.toContain('a line that is gone'));
	});
});
