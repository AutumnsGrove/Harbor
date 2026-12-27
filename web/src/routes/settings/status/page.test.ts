// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import type { StatusResponse } from '#lib/api';

import Page from './+page.svelte';

const json = (body: unknown) =>
	new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } });

function statusFixture(overrides: Partial<StatusResponse> = {}): StatusResponse {
	return {
		status: 'ok',
		version: 'r599.test',
		uptimeSeconds: 3660,
		items_total: 1485,
		queue_depth: 0,
		failed: 2,
		saved_this_week: 5,
		needs_attention: 1,
		mirror_pending: 0,
		disk_used_pct: 19.1,
		disk_warn_pct: 85,
		last_backup: new Date().toISOString(),
		last_backup_bytes: 2 * 1024 * 1024,
		last_link_check: '2026-12-25T00:04:24Z',
		next_maintenance: '2026-12-26T03:10:00Z',
		poll_configured: true,
		last_poll: new Date().toISOString(),
		last_poll_ok: new Date().toISOString(),
		poll_error: '',
		vector_cache: { vectors: 1485, dims: 1024, model: 'pplx-embed', embedder: true },
		...overrides
	};
}

function stubStatus(body: StatusResponse) {
	vi.stubGlobal(
		'fetch',
		vi.fn(async () => json(body))
	);
}

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

describe('settings status page', () => {
	it('shows the loop, queue, backup, link check, disk and cache state', async () => {
		stubStatus(statusFixture());
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('r599.test'));
		const text = container.textContent ?? '';
		expect(text).toContain('1,485');
		expect(text).toContain('1 waiting');
		expect(text).toContain('All media is mirrored');
		expect(text).toContain('Polling');
		expect(text).toContain('2.0 MB');
		expect(text).toContain('19.1%');
		expect(text).toContain('1,485 vectors · 1024 dims · pplx-embed');
		expect(text).toContain('Available');
		expect(text).toContain('Next maintenance');
	});

	it('marks a failing poll loop and a stale backup amber', async () => {
		stubStatus(
			statusFixture({
				poll_error: 'worker unreachable',
				last_backup: '2026-12-20T03:10:00Z'
			})
		);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('Failing'));
		const text = container.textContent ?? '';
		expect(text).toContain('worker unreachable');
		expect(text).toContain('Stale');
		expect(container.querySelectorAll('.pill.amb').length).toBeGreaterThanOrEqual(2);
	});

	it('warns above the storage guardrail with what to do, and stays quiet below it', async () => {
		stubStatus(statusFixture({ disk_used_pct: 91.2, disk_warn_pct: 85 }));
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('Disk is 91.2% full'));
		const text = container.textContent ?? '';
		expect(text).toContain('warning at 85%');
		expect(text).toMatch(/Export\s+a copy, prune old archives, or delete media files/);
		expect(text).toContain('saves still work');
		expect(text).toContain('Above 85% guardrail');
		expect(container.querySelector('.callout.amb')).not.toBeNull();
	});

	it('shows no storage warning below the guardrail', async () => {
		stubStatus(statusFixture({ disk_used_pct: 19.1, disk_warn_pct: 85 }));
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('19.1%'));
		const text = container.textContent ?? '';
		expect(text).not.toContain('Disk is 19.1% full');
		expect(text).not.toContain('guardrail');
	});

	it('says when there is no Worker configured and shows what is waiting', async () => {
		stubStatus(
			statusFixture({
				poll_configured: false,
				last_poll: null,
				last_poll_ok: null,
				needs_attention: 0,
				mirror_pending: 3,
				vector_cache: { vectors: 0, dims: 0, model: '', embedder: false }
			})
		);
		const { container } = render(Page);
		await waitFor(() => expect(container.textContent).toContain('No Worker configured'));
		const text = container.textContent ?? '';
		expect(text).toContain('3 media files to copy to R2');
		expect(text).toContain('Nothing waiting');
		expect(text).toContain('Not loaded');
		expect(text).toContain('Not configured (keyword search only)');
	});
});
