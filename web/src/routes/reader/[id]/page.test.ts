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

function readerFixture(highlights: Highlight[] = [highlightFixture()], listen = false) {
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
		listen,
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
	// jsdom has no scrolling; the follow tests set their own spy on window.scrollBy.
	Object.defineProperty(window, 'scrollBy', {
		configurable: true,
		writable: true,
		value: vi.fn()
	});
	// jsdom has no audio: play dispatches the same event a real element would,
	// and load/pause are no-ops so the Listen dock can be driven in tests.
	Object.defineProperty(HTMLMediaElement.prototype, 'load', { configurable: true, value: () => {} });
	Object.defineProperty(HTMLMediaElement.prototype, 'pause', {
		configurable: true,
		value: function (this: HTMLMediaElement) {
			this.dispatchEvent(new Event('pause'));
		}
	});
	Object.defineProperty(HTMLMediaElement.prototype, 'play', {
		configurable: true,
		value: function (this: HTMLMediaElement) {
			this.dispatchEvent(new Event('play'));
			return Promise.resolve();
		}
	});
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
		// The colour is part of the mark's accessible name, not its hue alone.
		expect(mark.getAttribute('aria-label')).toBe('Amber highlight: the lamp is lit.');
		expect(container.textContent).toContain('the good line');
		// The list dot carries the same colour class, and the row names the colour.
		expect(container.querySelector('.hl-dot.hl-amber')).toBeTruthy();
		expect(container.querySelector('button.hl-row')?.textContent).toContain('Amber highlight');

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

	it('reaches the selection toolbar from the keyboard, moves along it, and escapes', async () => {
		stubFetch();
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('mark.hl[data-highlight-id="h1"]')).toBeTruthy());

		select(container, 'the boats come home');
		await waitFor(() => expect(screen.getByRole('toolbar', { name: 'Highlight this selection' })).toBeTruthy());
		const first = screen.getByRole('button', { name: 'Highlight in amber' });
		const last = screen.getByRole('button', { name: 'Highlight in blue' });

		// Shift+Tab reaches the end of the toolbar without losing the selection anchor.
		await fireEvent.keyDown(document.body, { key: 'Tab', shiftKey: true });
		expect(document.activeElement).toBe(last);

		// Tab from the page reaches the first colour; inside the toolbar Tab is left alone.
		(document.activeElement as HTMLElement).blur();
		await fireEvent.keyDown(document.body, { key: 'Tab' });
		expect(document.activeElement).toBe(first);
		const inside = new KeyboardEvent('keydown', { key: 'Tab', bubbles: true, cancelable: true });
		first.dispatchEvent(inside);
		expect(inside.defaultPrevented).toBe(false);

		// Modified keys stay the browser's: Alt+Arrow back and Ctrl+Home/End are not consumed.
		for (const modified of [
			{ key: 'ArrowLeft', altKey: true },
			{ key: 'Home', ctrlKey: true },
			{ key: 'End', metaKey: true }
		]) {
			const event = new KeyboardEvent('keydown', { ...modified, bubbles: true, cancelable: true });
			first.dispatchEvent(event);
			expect(event.defaultPrevented).toBe(false);
			expect(document.activeElement).toBe(first);
		}

		await fireEvent.keyDown(first, { key: 'ArrowRight' });
		expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Highlight in magenta' }));
		await fireEvent.keyDown(document.activeElement!, { key: 'ArrowLeft' });
		expect(document.activeElement).toBe(first);

		await fireEvent.keyDown(first, { key: 'Escape' });
		await waitFor(() => expect(screen.queryByRole('toolbar')).toBeNull());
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
		expect(container.textContent).not.toContain('Amber highlight');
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

describe('reader listen', () => {
	const LISTEN_READY = {
		state: 'ready',
		duration_ms: 600,
		parts: [
			{
				audio: '/api/items/item-1/listen/audio?src=%2Faudio%2Fassembly%2Faud-1',
				duration_ms: 600
			}
		],
		words: [
			[0, 2, 0, 200],
			[3, 7, 200, 400],
			[8, 11, 400, 600]
		]
	};

	function stubListenFetch(startResponse: unknown, pollResponse?: unknown) {
		const calls: string[] = [];
		const fetchMock = vi.fn(async (path: string, init?: RequestInit) => {
			const method = init?.method ?? 'GET';
			calls.push(`${method} ${path}`);
			const json = (value: unknown) =>
				new Response(JSON.stringify(value), {
					status: 200,
					headers: { 'content-type': 'application/json' }
				});
			if (path === '/api/items/item-1/reader' && method === 'GET') {
				return json(readerFixture([highlightFixture()], true));
			}
			if (path === '/api/items/item-1/listen' && method === 'POST') return json(startResponse);
			if (path === '/api/items/item-1/listen/job-1' && method === 'GET') {
				return json(pollResponse ?? LISTEN_READY);
			}
			throw new Error(`unexpected fetch ${method} ${path}`);
		});
		vi.stubGlobal('fetch', fetchMock);
		return calls;
	}

	it('does not offer Listen when the server says it is not set up', async () => {
		stubFetch();
		render(Page);
		await waitFor(() => expect(screen.getByRole('heading', { name: 'The Harbor at Dusk' })).toBeTruthy());
		expect(screen.queryByRole('button', { name: 'Listen' })).toBeNull();
	});

	it('plays with a moving word overlay and leaves the article DOM alone', async () => {
		stubListenFetch(LISTEN_READY);
		const { container } = render(Page);
		await waitFor(() => expect(container.querySelector('mark.hl[data-highlight-id="h1"]')).toBeTruthy());

		const reading = container.querySelector('.reading')!;
		const before = reading.innerHTML;
		const listen = screen.getByRole('button', { name: 'Listen' });
		expect(listen.getAttribute('aria-pressed')).toBe('false');

		await fireEvent.click(listen);
		await waitFor(() => expect(screen.getByRole('region', { name: 'Listen' })).toBeTruthy());
		// The word overlay lights the first word through Harbor's own source map.
		await waitFor(() =>
			expect(container.querySelector('.listen-word')?.getAttribute('data-word-start')).toBe('0')
		);
		expect(container.querySelectorAll('.listen-word-box').length).toBeGreaterThan(0);
		// The dock offers play/pause, the clock and the way out.
		expect(screen.getByRole('button', { name: 'Pause' })).toBeTruthy();
		expect(container.querySelector('.listen-time')?.textContent).toContain('0:00');
		expect(screen.getAllByRole('button', { name: 'Stop listening' }).length).toBe(2);
		// The audio plays from Harbor's proxy, never a Glimmer address.
		const audio = container.querySelector('audio')!;
		expect(audio.getAttribute('src')).toBe(LISTEN_READY.parts[0]!.audio);
		// The reader's own highlights and text are exactly as they were: the
		// moving highlight is an overlay, not an edit to the DOM.
		expect(container.querySelector('.reading')!.innerHTML).toBe(before);
		expect(container.querySelector('mark.hl[data-highlight-id="h1"]')).toBeTruthy();
		expect(reading.querySelector('mark.listen-word-box')).toBeNull();

		// Pause leaves the word lit and offers Play again.
		await fireEvent.click(screen.getByRole('button', { name: 'Pause' }));
		await waitFor(() => expect(screen.getByRole('button', { name: 'Play' })).toBeTruthy());

		// Stopping removes the dock, the audio and the overlay, and restores the reader.
		const stops = screen.getAllByRole('button', { name: 'Stop listening' });
		await fireEvent.click(stops[stops.length - 1]!);
		await waitFor(() => expect(screen.queryByRole('region', { name: 'Listen' })).toBeNull());
		expect(container.querySelector('audio')).toBeNull();
		expect(container.querySelector('.listen-word')).toBeNull();
		expect(container.querySelector('.reading')!.innerHTML).toBe(before);
	});

	it('shows the failure sentence in the dock and closes back to the reader', async () => {
		const failure = {
			state: 'failed',
			message: "Couldn't make audio for this article right now. Try Listen again in a moment."
		};
		stubListenFetch(failure);
		render(Page);
		await waitFor(() => expect(screen.getByRole('button', { name: 'Listen' })).toBeTruthy());

		await fireEvent.click(screen.getByRole('button', { name: 'Listen' }));
		await waitFor(() => expect(screen.getByRole('region', { name: 'Listen' })).toBeTruthy());
		await waitFor(() =>
			expect(screen.getByRole('status').textContent).toContain("Couldn't make audio for this article")
		);
		await fireEvent.click(screen.getByRole('button', { name: 'Close' }));
		await waitFor(() => expect(screen.queryByRole('region', { name: 'Listen' })).toBeNull());
	});

	it('moves to the next part when the first one ends', async () => {
		const parted = {
			...LISTEN_READY,
			duration_ms: 1000,
			parts: [
				{ audio: '/api/items/item-1/listen/audio?src=%2Faudio%2Frendition%2Fp0', duration_ms: 400 },
				{ audio: '/api/items/item-1/listen/audio?src=%2Faudio%2Frendition%2Fp1', duration_ms: 600 }
			]
		};
		stubListenFetch(parted);
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('button', { name: 'Listen' })).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Listen' }));
		await waitFor(() => expect(container.querySelector('audio')?.getAttribute('src')).toBe(parted.parts[0]!.audio));
		container.querySelector('audio')!.dispatchEvent(new Event('ended'));
		await waitFor(() => expect(container.querySelector('audio')?.getAttribute('src')).toBe(parted.parts[1]!.audio));
	});

	it('brings the spoken word back into the middle of the screen', async () => {
		const scrollBy = vi.fn();
		window.scrollBy = scrollBy;
		stubListenFetch(LISTEN_READY);
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('button', { name: 'Listen' })).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'Listen' }));
		await waitFor(() => expect(container.querySelector('.listen-word')?.getAttribute('data-word-start')).toBe('0'));
		await waitFor(() => expect(scrollBy).toHaveBeenCalled());
		const move = scrollBy.mock.calls[0]?.[0] as ScrollToOptions;
		// The stubbed word rect sits at top 100, height 20, above the comfortable band of the viewport.
		expect(move.behavior).toBe('smooth');
		expect(move.top).toBeCloseTo(110 - window.innerHeight / 2, 0);
	});

	it('leaves the page alone while a hand is on the scroll', async () => {
		const scrollBy = vi.fn();
		window.scrollBy = scrollBy;
		stubListenFetch(LISTEN_READY);
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('button', { name: 'Listen' })).toBeTruthy());
		window.dispatchEvent(new Event('wheel'));
		await fireEvent.click(screen.getByRole('button', { name: 'Listen' }));
		await waitFor(() => expect(container.querySelector('.listen-word')?.getAttribute('data-word-start')).toBe('0'));
		expect(scrollBy).not.toHaveBeenCalled();
	});

	it('polls while narration prepares, then plays the finished audio', async () => {
		vi.useFakeTimers();
		// Under fake timers a fetch response takes several microtask turns to
		// reach the component; advance zero time and drain them rather than
		// guessing how many Promise.resolve() calls are enough.
		const settle = async () => {
			await vi.advanceTimersByTimeAsync(0);
			for (let i = 0; i < 10; i++) await Promise.resolve();
		};
		try {
			const calls = stubListenFetch(
				{ state: 'waiting', job: 'job-1', done: 1, total: 3 },
				LISTEN_READY
			);
			const { container } = render(Page);
			await settle();
			const listen = screen.getByRole('button', { name: 'Listen' });

			await fireEvent.click(listen);
			await settle();
			expect(container.textContent).toContain('Preparing audio…');
			expect(container.textContent).toContain('1 of 3');

			await vi.advanceTimersByTimeAsync(1300);
			await settle();
			expect(calls).toContain('GET /api/items/item-1/listen/job-1');
			expect(container.querySelector('.listen-dock')).toBeTruthy();
			expect(container.querySelector('audio')?.getAttribute('src')).toBe(LISTEN_READY.parts[0]!.audio);
		} finally {
			vi.useRealTimers();
		}
	});
});
