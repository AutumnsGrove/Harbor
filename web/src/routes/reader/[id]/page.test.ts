// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest';

import type { Highlight } from '#lib/api';

import Page from './+page.svelte';

// The reader page: it renders the server's sanitised HTML, paints the
// highlights the server placed, turns a selection into a highlight, edits a
// highlight's annotation, and keeps unplaceable highlights in their own group.

vi.mock('$app/state', () => ({ page: { params: { id: 'item-1' } } }));

const HTML =
	'<p data-block="0">At dawn the keeper walks the pier and sees that the lamp is lit.</p>' +
	'<p data-block="1">At night the boats come home and the lamp is lit.</p>';
const TEXT =
	'At dawn the keeper walks the pier and sees that the lamp is lit. At night the boats come home and the lamp is lit.';
const FIRST_QUOTE = 'the lamp is lit.';
const firstStart = TEXT.indexOf(FIRST_QUOTE);

function highlightFixture(overrides: Partial<Highlight> = {}): Highlight {
	return {
		id: 'h1',
		itemId: 'item-1',
		quote: FIRST_QUOTE,
		note: 'the good line',
		color: 'amber',
		detached: false,
		start: firstStart,
		end: firstStart + FIRST_QUOTE.length,
		createdAt: '2026-12-17T10:00:00Z',
		...overrides
	};
}

function readerFixture(highlights: Highlight[] = [highlightFixture()]) {
	return {
		item: {
			id: 'item-1',
			title: 'The Harbor at Dusk',
			url: 'https://example.test/harbor',
			kind: 'article',
			savedAt: '2026-12-17T10:00:00Z'
		},
		html: HTML,
		text: TEXT,
		hash: 'version-1',
		blocks: 2,
		highlightable: true,
		highlights
	};
}

type Call = { path: string; method: string; body: unknown };

function stubFetch(fixture = readerFixture()) {
	const calls: Call[] = [];
	const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
		const method = init?.method ?? 'GET';
		const body = init?.body ? JSON.parse(String(init.body)) : undefined;
		calls.push({ path, method, body });
		const json = (value: unknown) =>
			new Response(JSON.stringify(value), { status: 200, headers: { 'content-type': 'application/json' } });

		if (path === '/api/items/item-1/reader' && method === 'GET') return json(fixture);
		if (path === '/api/items/item-1/highlights' && method === 'POST') {
			const input = body as { quote: string; color: string };
			const created: Highlight = {
				id: 'h-new',
				itemId: 'item-1',
				quote: input.quote,
				note: '',
				color: input.color as Highlight['color'],
				detached: false,
				start: TEXT.indexOf(input.quote),
				end: TEXT.indexOf(input.quote) + input.quote.length,
				createdAt: '2026-12-17T11:00:00Z'
			};
			return json({ highlight: created });
		}
		if (path.startsWith('/api/highlights/') && method === 'PATCH') {
			const before = fixture.highlights.find((hl) => path.endsWith(hl.id)) ?? fixture.highlights[0]!;
			const patch = body as Partial<Highlight>;
			return json({ highlight: { ...before, ...patch } });
		}
		if (path.startsWith('/api/highlights/') && method === 'DELETE') {
			return new Response(null, { status: 204 });
		}
		throw new Error(`unexpected fetch ${method} ${path}`);
	});
	vi.stubGlobal('fetch', fetchMock);
	return calls;
}

beforeAll(() => {
	// jsdom has no layout, so Range has no geometry; the toolbar only needs
	// numbers to position itself above the selection.
	Range.prototype.getBoundingClientRect = () =>
		({
			top: 100,
			left: 40,
			right: 160,
			bottom: 120,
			width: 120,
			height: 20,
			x: 40,
			y: 100,
			toJSON: () => ({})
		}) as DOMRect;
});

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	window.getSelection()?.removeAllRanges();
	document.querySelectorAll('mark.hl').forEach((m) => m.replaceWith(...Array.from(m.childNodes)));
});

function textNodeIn(container: HTMLElement, needle: string): Text {
	const walker = document.createTreeWalker(container, NodeFilter.SHOW_TEXT);
	for (let node = walker.nextNode(); node; node = walker.nextNode()) {
		if ((node as Text).data.includes(needle)) return node as Text;
	}
	throw new Error(`no text node holds ${needle}`);
}

function select(container: HTMLElement, needle: string) {
	const node = textNodeIn(container, needle);
	const at = node.data.indexOf(needle);
	const range = document.createRange();
	range.setStart(node, at);
	range.setEnd(node, at + needle.length);
	const selection = window.getSelection()!;
	selection.removeAllRanges();
	selection.addRange(range);
	document.dispatchEvent(new Event('selectionchange'));
	return range;
}

describe('reader page', () => {
	it('renders the article, its title and its painted highlights', async () => {
		stubFetch();
		const { container } = render(Page);

		await waitFor(() => expect(screen.getByRole('heading', { name: 'The Harbor at Dusk' })).toBeTruthy());
		expect(container.querySelector('.reading p')).toBeTruthy();
		await waitFor(() => expect(container.querySelector('mark.hl[data-highlight-id="h1"]')).toBeTruthy());
		const mark = container.querySelector('mark.hl[data-highlight-id="h1"]')!;
		expect(mark.className).toContain('hl-amber');
		expect(mark.textContent).toBe(FIRST_QUOTE);
		expect(container.textContent).toContain('the good line');
		// The list dot carries the same colour class.
		expect(container.querySelector('.hl-dot.hl-amber')).toBeTruthy();

		// The reader is the main viewer; the original page is one click away.
		const original = screen.getByRole('link', { name: /Open original page/ });
		expect(original.getAttribute('href')).toBe('https://example.test/harbor');
	});

	it('lists detached highlights separately with their reason', async () => {
		stubFetch(
			readerFixture([
				highlightFixture(),
				highlightFixture({
					id: 'h2',
					quote: 'a line that is gone',
					note: 'old note',
					color: 'teal',
					detached: true,
					start: undefined,
					end: undefined,
					reason: 'the original text is gone'
				})
			])
		);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain("Couldn't place these"));
		expect(container.textContent).toContain('a line that is gone');
		expect(container.textContent).toContain('the original text is gone');
		// Not painted on the text.
		expect(container.querySelector('mark.hl[data-highlight-id="h2"]')).toBeNull();
	});

	it('turns a selection into a highlight in the chosen colour', async () => {
		const calls = stubFetch();
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('mark.hl[data-highlight-id="h1"]')).toBeTruthy());

		select(container, 'the boats come home');
		await waitFor(() => expect(screen.getByRole('toolbar', { name: 'Highlight this selection' })).toBeTruthy());
		for (const color of ['amber', 'magenta', 'teal', 'blue']) {
			const button = screen.getByRole('button', { name: `Highlight in ${color}` });
			expect(button).toBeTruthy();
			// The colour class that sets --hl, not a name app.css does not style.
			expect(button.querySelector(`.hl-swatch.hl-${color}`)).toBeTruthy();
		}

		await fireEvent.click(screen.getByRole('button', { name: 'Highlight in teal' }));
		await waitFor(() => expect(calls.some((c) => c.method === 'POST')).toBe(true));
		const post = calls.find((c) => c.method === 'POST')!;
		expect(post.path).toBe('/api/items/item-1/highlights');
		const body = post.body as { quote: string; prefix: string; suffix: string; ordinal: number; color: string };
		expect(body.quote).toBe('the boats come home');
		expect(body.color).toBe('teal');
		expect(body.ordinal).toBe(0);
		expect(body.prefix.endsWith('At night ')).toBe(true);
		expect(body.suffix.startsWith(' and the lamp is lit.')).toBe(true);

		await waitFor(() => expect(container.querySelector('mark.hl[data-highlight-id="h-new"]')).toBeTruthy());
		expect(screen.queryByRole('toolbar')).toBeNull();
	});

	it('opens the annotation editor on a highlight and saves the note and colour', async () => {
		const calls = stubFetch();
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('mark.hl[data-highlight-id="h1"]')).toBeTruthy());

		await fireEvent.click(container.querySelector('mark.hl[data-highlight-id="h1"]')!);
		const dialog = await screen.findByRole('dialog', { name: 'Annotation' });
		const note = dialog.querySelector('textarea')!;
		expect(note.value).toBe('the good line');

		await fireEvent.input(note, { target: { value: 'a better note' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Colour: magenta' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));

		await waitFor(() => expect(calls.some((c) => c.method === 'PATCH')).toBe(true));
		const patch = calls.find((c) => c.method === 'PATCH')!;
		expect(patch.path).toBe('/api/highlights/h1');
		expect(patch.body).toEqual({ note: 'a better note', color: 'magenta' });

		await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
		expect(container.textContent).toContain('a better note');
	});

	it('deletes a detached highlight only after confirming', async () => {
		const calls = stubFetch(
			readerFixture([
				highlightFixture({
					id: 'h2',
					quote: 'a line that is gone',
					note: '',
					color: 'teal',
					detached: true,
					start: undefined,
					end: undefined,
					reason: 'the original text is gone'
				})
			])
		);
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('button', { name: 'Delete highlight: a line that is gone' })).toBeTruthy());

		await fireEvent.click(screen.getByRole('button', { name: 'Delete highlight: a line that is gone' }));
		expect(calls.some((c) => c.method === 'DELETE')).toBe(false);
		await fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

		await waitFor(() => expect(calls.some((c) => c.method === 'DELETE')).toBe(true));
		expect(calls.find((c) => c.method === 'DELETE')!.path).toBe('/api/highlights/h2');
		await waitFor(() => expect(container.textContent).not.toContain('a line that is gone'));
	});

	it('lists an imported highlight as kept from the import', async () => {
		stubFetch(
			readerFixture([
				highlightFixture({ id: 'h3', quote: 'kept from raindrop', note: '', imported: true, start: undefined, end: undefined })
			])
		);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('kept from raindrop'));
		expect(container.textContent).toContain('Kept from your import');
		expect(container.querySelector('.hl-dot.hl-imported')).not.toBeNull();
	});

	it('says view-only for a piece that cannot be highlighted', async () => {
		const fixture = { ...readerFixture([]), highlightable: false, html: '', text: '', blocks: 0 };
		stubFetch(fixture);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('view-only'));
		expect(container.querySelector('.reading')).toBeNull();
	});
});
