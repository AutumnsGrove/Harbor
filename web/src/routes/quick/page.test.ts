// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import Page from './+page.svelte';

// plans/04 exit 4 — one field, Enter saves, and a save that cannot reach Harbor
// says so and keeps what was typed.

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

function saved(title = 'Example') {
	return new Response(JSON.stringify({ item: { id: 'i1', title, url: null }, merged: false }), {
		status: 201,
		headers: { 'content-type': 'application/json' }
	});
}

describe('the quick-save page', () => {
	it('saves a pasted link as a quick save, clears the field and lists it', async () => {
		const fetch = vi.fn(async () => saved('A page'));
		vi.stubGlobal('fetch', fetch);
		render(Page);

		const field = screen.getByLabelText('Link or note') as HTMLInputElement;
		await fireEvent.input(field, { target: { value: 'https://example.com/a' } });
		await fireEvent.submit(field.closest('form') as HTMLFormElement);

		await waitFor(() => expect(screen.getByText('A page')).toBeTruthy());
		const [path, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
		expect(path).toBe('/api/items');
		expect(JSON.parse(String(init.body))).toEqual({ url: 'https://example.com/a', source: 'quick' });
		expect(field.value).toBe('');
	});

	it('saves plain text as a note', async () => {
		const fetch = vi.fn(async () => saved('milk'));
		vi.stubGlobal('fetch', fetch);
		render(Page);

		const field = screen.getByLabelText('Link or note') as HTMLInputElement;
		await fireEvent.input(field, { target: { value: 'buy milk' } });
		await fireEvent.submit(field.closest('form') as HTMLFormElement);

		await waitFor(() => expect(fetch).toHaveBeenCalled());
		const init = (fetch.mock.calls[0] as unknown as [string, RequestInit])[1];
		expect(JSON.parse(String(init.body))).toEqual({ note: 'buy milk', source: 'quick' });
	});

	it('fails visibly when nothing answers, and keeps the text', async () => {
		vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))));
		render(Page);

		const field = screen.getByLabelText('Link or note') as HTMLInputElement;
		await fireEvent.input(field, { target: { value: 'https://example.com/b' } });
		await fireEvent.submit(field.closest('form') as HTMLFormElement);

		await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Tailscale'));
		expect(field.value).toBe('https://example.com/b');
	});

	it('asks for something instead of saving an empty field', async () => {
		const fetch = vi.fn();
		vi.stubGlobal('fetch', fetch);
		render(Page);

		await fireEvent.submit(screen.getByLabelText('Link or note').closest('form') as HTMLFormElement);

		expect(screen.getByRole('alert').textContent).toContain('Paste a link');
		expect(fetch).not.toHaveBeenCalled();
	});
});
