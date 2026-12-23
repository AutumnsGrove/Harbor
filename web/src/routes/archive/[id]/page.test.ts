// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import Page from './+page.svelte';

vi.mock('$app/state', () => ({ page: { params: { id: 'item-1' } } }));

const ARCHIVE = {
	item: { id: 'item-1', title: 'The Harbor at Dusk', url: 'https://example.test/harbor' },
	available: true,
	html: true,
	screenshot: true,
	pdf: false,
	contentHash: 'abc123',
	updatedAt: '2026-12-23T01:00:00Z'
};

function stubFetch(body: unknown = ARCHIVE) {
	const calls: string[] = [];
	vi.stubGlobal(
		'fetch',
		vi.fn(async (path: string) => {
			calls.push(path);
			return new Response(JSON.stringify(body), {
				status: 200,
				headers: { 'content-type': 'application/json' }
			});
		})
	);
	return calls;
}

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

describe('archive viewer', () => {
	it('shows the screenshot first and loads the archived HTML in a sandboxed iframe on demand', async () => {
		const calls = stubFetch();
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('heading', { name: 'The Harbor at Dusk' })).toBeTruthy());
		expect(calls).toContain('/api/items/item-1/archive');

		const shot = container.querySelector('img.archive-shot') as HTMLImageElement | null;
		expect(shot?.getAttribute('src')).toBe('/api/items/item-1/archive/screenshot');
		expect(container.querySelector('iframe')).toBeNull();

		await fireEvent.click(screen.getByRole('button', { name: 'View archive' }));
		const frame = container.querySelector('iframe') as HTMLIFrameElement | null;
		expect(frame).toBeTruthy();
		// The sandbox boundary: empty sandbox attribute, no allow-* exceptions.
		expect(frame?.getAttribute('sandbox')).toBe('');
		expect(frame?.hasAttribute('allow')).toBe(false);
		expect(frame?.getAttribute('src')).toBe('/api/items/item-1/archive/html');
		expect(frame?.getAttribute('sandbox')).not.toContain('allow-scripts');
		expect(frame?.getAttribute('sandbox')).not.toContain('allow-same-origin');

		const htmlDownload = screen.getByRole('link', { name: /Download HTML/ });
		expect(htmlDownload.getAttribute('href')).toBe('/api/items/item-1/archive/html?download=1');
		const pdfDownload = screen.getByRole('link', { name: /Download PDF/ });
		expect(pdfDownload.getAttribute('href')).toBe('/api/items/item-1/archive/pdf?download=1');
	});

	it('toggles the iframe closed again', async () => {
		stubFetch();
		const { container } = render(Page);
		await waitFor(() => expect(screen.getByRole('button', { name: 'View archive' })).toBeTruthy());
		await fireEvent.click(screen.getByRole('button', { name: 'View archive' }));
		expect(container.querySelector('iframe')).toBeTruthy();
		await fireEvent.click(screen.getByRole('button', { name: 'Hide archived page' }));
		expect(container.querySelector('iframe')).toBeNull();
	});

	it('says there is no archive yet', async () => {
		stubFetch({ ...ARCHIVE, available: false, html: false, screenshot: false, pdf: false });
		render(Page);
		await waitFor(() => expect(screen.getByRole('heading', { name: 'No archive yet' })).toBeTruthy());
		expect(screen.queryByRole('button', { name: 'View archive' })).toBeNull();
	});
});
