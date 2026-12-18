// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { Item } from '#lib/api';

import CardMenu from './CardMenu.svelte';
import DetailsEditor from './DetailsEditor.svelte';
import PictureControls from './PictureControls.svelte';

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

const json = (body: unknown, status = 200) =>
	new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

function item(overrides: Partial<Item> = {}): Item {
	return {
		id: 'i1',
		url: 'https://example.test/a',
		urlOriginal: 'https://example.test/a',
		title: 'A page',
		note: '',
		summary: 'Model summary',
		kind: 'article',
		kindSource: 'ai',
		source: 'app',
		state: 'ready',
		createdAt: '2025-01-01T10:00:00Z',
		savedAt: '2025-02-01T10:00:00Z',
		updatedAt: '2025-02-01T10:00:00Z',
		...overrides
	};
}

describe('rename from a card', () => {
	it('opens from the menu, saves the new title and hands the row back', async () => {
		const fetch = vi.fn(async (_path: string, _init?: RequestInit) =>
			json({ item: item({ title: 'Better name' }) })
		);
		vi.stubGlobal('fetch', fetch);
		const onrenamed = vi.fn();
		render(CardMenu, { item: item(), onrenamed });

		await fireEvent.click(screen.getByRole('button', { name: /options for a page/i }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }));
		const input = screen.getByLabelText('New title') as HTMLInputElement;
		expect(input.value).toBe('A page');
		await fireEvent.input(input, { target: { value: 'Better name' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));

		await waitFor(() => expect(onrenamed).toHaveBeenCalled());
		expect(onrenamed.mock.calls[0]?.[0].title).toBe('Better name');
		const [path, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
		expect(path).toBe('/api/items/i1');
		expect(init.method).toBe('PATCH');
		expect(JSON.parse(init.body as string)).toEqual({ title: 'Better name' });
	});

	it('keeps what was typed and says why when the rename fails', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => json({ error: 'the library is not open' }, 503)));
		const onrenamed = vi.fn();
		render(CardMenu, { item: item(), onrenamed });

		await fireEvent.click(screen.getByRole('button', { name: /options for/i }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }));
		const input = screen.getByLabelText('New title') as HTMLInputElement;
		await fireEvent.input(input, { target: { value: 'Typed name' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));

		await screen.findByRole('alert');
		expect(screen.getByRole('alert').textContent).toContain('the library is not open');
		expect((screen.getByLabelText('New title') as HTMLInputElement).value).toBe('Typed name');
		expect(onrenamed).not.toHaveBeenCalled();
	});

	it('does nothing when the name did not change', async () => {
		const fetch = vi.fn();
		vi.stubGlobal('fetch', fetch);
		render(CardMenu, { item: item(), onrenamed: vi.fn() });
		await fireEvent.click(screen.getByRole('button', { name: /options for/i }));
		await fireEvent.click(screen.getByRole('menuitem', { name: 'Rename' }));
		await fireEvent.click(screen.getByRole('button', { name: 'Save' }));
		expect(fetch).not.toHaveBeenCalled();
		expect(screen.queryByLabelText('New title')).toBeNull();
	});
});

describe('the details form', () => {
	it('sends only what moved and says when a date moved with another', async () => {
		const fetch = vi.fn(async () =>
			json({ item: item({ summary: 'Mine' }), adjusted: ['savedAt'] })
		);
		vi.stubGlobal('fetch', fetch);
		const onsaved = vi.fn();
		render(DetailsEditor, { item: item(), onsaved });

		await fireEvent.click(screen.getByRole('button', { name: 'Edit details' }));
		await fireEvent.input(screen.getByLabelText('Summary'), { target: { value: 'Mine' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save details' }));

		await waitFor(() => expect(onsaved).toHaveBeenCalled());
		const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
		expect(JSON.parse(init.body as string)).toEqual({ summary: 'Mine' });
		expect(onsaved.mock.calls[0]?.[1]).toContain('saved date moved');
	});

	it('restates the re-save rule and keeps the typed text when it fails', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => json({ error: 'a date cannot be in the future' }, 422)));
		render(DetailsEditor, { item: item(), onsaved: vi.fn() });

		await fireEvent.click(screen.getByRole('button', { name: 'Edit details' }));
		expect(document.body.textContent?.replace(/\s+/g, ' ')).toContain(
			'Saving the same link again updates it; the original date stays.'
		);
		await fireEvent.input(screen.getByLabelText('Saved date'), { target: { value: '2999-01-01T10:00' } });
		await fireEvent.click(screen.getByRole('button', { name: 'Save details' }));

		await screen.findByRole('alert');
		expect(screen.getByRole('alert').textContent).toContain('future');
		expect((screen.getByLabelText('Saved date') as HTMLInputElement).value).toBe('2999-01-01T10:00');
	});

	it('offers to hand a summary the person wrote back to the model', async () => {
		const fetch = vi.fn(async () => json({ item: item() }));
		vi.stubGlobal('fetch', fetch);
		render(DetailsEditor, { item: item({ edited: ['summary'] }), onsaved: vi.fn() });
		await fireEvent.click(screen.getByRole('button', { name: 'Edit details' }));
		await fireEvent.click(screen.getByRole('button', { name: "Reset to the model's version" }));
		await waitFor(() => expect(fetch).toHaveBeenCalled());
		const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
		expect(JSON.parse(init.body as string)).toEqual({ reset: ['summary'] });
	});
});

describe('picture controls', () => {
	it('offers the page picture back only once it was replaced or removed', () => {
		const { unmount } = render(PictureControls, {
			item: item({ cover: 'abc' }),
			onchange: vi.fn(),
			onproblem: vi.fn()
		});
		expect(screen.queryByRole('button', { name: "Use the page's picture" })).toBeNull();
		expect(screen.getByRole('button', { name: 'Remove' })).toBeTruthy();
		unmount();

		render(PictureControls, {
			item: item({ coverSource: 'none' }),
			onchange: vi.fn(),
			onproblem: vi.fn()
		});
		expect(screen.getByRole('button', { name: "Use the page's picture" })).toBeTruthy();
		expect(screen.queryByRole('button', { name: 'Remove' })).toBeNull();
	});

	it('restores the page picture with one PATCH and reports a refused address', async () => {
		const fetch = vi
			.fn()
			.mockResolvedValueOnce(json({ item: item({ cover: 'abc' }) }))
			.mockResolvedValueOnce(json({ error: 'Harbor could not fetch that picture' }, 422));
		vi.stubGlobal('fetch', fetch);
		const onchange = vi.fn();
		const onproblem = vi.fn();
		render(PictureControls, { item: item({ coverSource: 'none' }), onchange, onproblem });

		await fireEvent.click(screen.getByRole('button', { name: "Use the page's picture" }));
		await waitFor(() => expect(onchange).toHaveBeenCalled());
		const [, init] = fetch.mock.calls[0] as [string, RequestInit];
		expect(init.method).toBe('PATCH');
		expect(JSON.parse(init.body as string)).toEqual({ coverSource: 'page' });

		await fireEvent.click(screen.getByRole('button', { name: 'Use an image address' }));
		await fireEvent.input(screen.getByLabelText('Image address'), {
			target: { value: 'http://127.0.0.1/x.png' }
		});
		await fireEvent.click(screen.getByRole('button', { name: 'Use it' }));
		await waitFor(() => expect(onproblem).toHaveBeenCalledWith('Harbor could not fetch that picture'));
		const [path, put] = fetch.mock.calls[1] as [string, RequestInit];
		expect(path).toBe('/api/items/i1/cover');
		expect(put.method).toBe('PUT');
	});
});
