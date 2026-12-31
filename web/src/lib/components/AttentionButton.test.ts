// @vitest-environment jsdom
import { cleanup, render } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { attention, refreshAttention } from '#lib/attention.svelte';

import AttentionButton from './AttentionButton.svelte';

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	attention.total = 0;
	attention.loaded = false;
});

function stub(total: number) {
	vi.stubGlobal(
		'fetch',
		vi.fn(async () =>
			new Response(JSON.stringify({ items: [], total }), {
				status: 200,
				headers: { 'content-type': 'application/json' }
			})
		)
	);
}

// plans/14-quiet-chrome.md: the hazard exists only while there are undismissed
// failures. Zero failures, nothing rendered at all.
describe('AttentionButton', () => {
	it('renders nothing at zero', async () => {
		stub(0);
		const { container } = render(AttentionButton);
		await Promise.resolve();
		expect(attention.total).toBe(0);
		expect(container.querySelector('.hz')).toBeNull();
		expect(container.textContent?.trim()).toBe('');
	});

	it('shows the count and routes to Needs attention when failures wait', async () => {
		stub(3);
		const { container } = render(AttentionButton);
		await vi.waitFor(() => expect(container.querySelector('.hz')).not.toBeNull());
		const link = container.querySelector('a.hz');
		expect(link?.getAttribute('href')).toBe('/needs-attention');
		expect(link?.getAttribute('aria-label')).toBe('Needs attention: 3 saves');
		expect(container.querySelector('.hz-count')?.textContent).toBe('3');
	});

	// Home mounts two of these and asks for itself: one question, not three.
	it('asks once however many mount together, and again when told to', async () => {
		stub(2);
		render(AttentionButton);
		render(AttentionButton);
		await vi.waitFor(() => expect(attention.loaded).toBe(true));
		render(AttentionButton);
		expect(fetch).toHaveBeenCalledTimes(1);
		await refreshAttention();
		expect(fetch).toHaveBeenCalledTimes(2);
	});
});
