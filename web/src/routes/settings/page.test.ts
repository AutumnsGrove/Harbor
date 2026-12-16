// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { COLUMNS_KEY } from '#lib/columns';

import Page from './+page.svelte';

// The columns toggle edits one stored value for the device class the Settings
// page is being read on, and a phone cannot pick a count that will not fit.

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	localStorage.clear();
	document.querySelectorAll('.app[data-test]').forEach((node) => node.remove());
});

function size(width: number) {
	Object.defineProperty(window, 'innerWidth', { value: width, configurable: true });
}

function appShell(width: number) {
	const shell = document.createElement('div');
	shell.className = 'app';
	shell.dataset.test = '';
	Object.defineProperty(shell, 'clientWidth', { value: width, configurable: true });
	document.body.appendChild(shell);
	return shell;
}

const json = (body: unknown) =>
	new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } });

function stubApi() {
	const fetch = vi.fn(async (path: string) => {
		if (path === '/api/version') return json({ version: 'r1.test', deployment: 'docker' });
		if (path === '/api/update/status') return json({ status: 'ok' });
		if (path === '/api/update/available') return json({ available: false });
		if (path.startsWith('/api/items')) return json({ items: [], next: null });
		if (path.startsWith('/api/usage')) {
			return json({
				month: '2026-12',
				monthToDateUsd: 0,
				totalUsd: 0,
				calls: 0,
				bySurface: [],
				byModel: [],
				byDay: [],
				avgCostPerItem: 0,
				itemsWithUsage: 0,
				days: 30,
				backlogItems: 0,
				budgetUsd: 5
			});
		}
		return json({});
	});
	vi.stubGlobal('fetch', fetch);
	return fetch;
}

function options(): HTMLButtonElement[] {
	const group = screen.getByRole('radiogroup', { name: 'Columns' });
	return Array.from(group.querySelectorAll('button'));
}

describe('Settings → Columns', () => {
	it('greys out choices a phone cannot fit and stores the phone value', async () => {
		size(390);
		stubApi();
		render(Page);

		await waitFor(() => expect(options()).toHaveLength(6));
		const buttons = options();
		expect(buttons.map((button) => button.disabled)).toEqual([false, false, true, true, true, true]);
		expect(buttons[1]?.getAttribute('aria-checked')).toBe('true');

		await fireEvent.click(buttons[0] as HTMLButtonElement);
		expect(JSON.parse(localStorage.getItem(COLUMNS_KEY) ?? '')).toEqual({ mobile: 1, wide: 4 });
		expect(options()[0]?.getAttribute('aria-checked')).toBe('true');
	});

	it('measures the app shell width, like the feed container query, not the viewport', async () => {
		// A vertical scrollbar can make the viewport wider than the shell. The
		// shell is what the feed's @container query measures, so Settings follows it.
		size(1000);
		appShell(600);
		stubApi();
		render(Page);

		await waitFor(() => expect(options()).toHaveLength(6));
		await waitFor(() =>
			expect(options().map((button) => button.disabled)).toEqual([false, false, true, true, true, true])
		);
		expect(options()[1]?.getAttribute('aria-checked')).toBe('true');
	});

	it('lets a tablet or desktop pick up to six and stores the wide value', async () => {
		size(1280);
		stubApi();
		render(Page);

		await waitFor(() => expect(options()).toHaveLength(6));
		const buttons = options();
		expect(buttons.some((button) => button.disabled)).toBe(false);
		expect(buttons[3]?.getAttribute('aria-checked')).toBe('true');

		await fireEvent.click(buttons[5] as HTMLButtonElement);
		expect(JSON.parse(localStorage.getItem(COLUMNS_KEY) ?? '')).toEqual({ mobile: 2, wide: 6 });
		expect(options()[5]?.getAttribute('aria-checked')).toBe('true');
	});
});
