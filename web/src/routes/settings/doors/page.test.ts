// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

import Page from './+page.svelte';

// plans/04 test 5 / exit 5 — rotation asks first, shows the plaintext once, and
// the page can only ever have the secret in the dialog that was just shown.

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
});

const json = (body: unknown) =>
	new Response(JSON.stringify(body), { status: 200, headers: { 'content-type': 'application/json' } });

const doors = (states: [string, string] = ['active', 'active']) => ({
	configured: true,
	doors: [
		{ id: 'telegram', label: 'Telegram', state: states[0], lastSeenAt: null },
		{ id: 'shortcut', label: 'iOS Shortcut', state: states[1], lastSeenAt: '2026-12-08T10:00:00Z' }
	]
});

function stub(handler: (path: string, init?: RequestInit) => Response) {
	const fetch = vi.fn(async (path: string, init?: RequestInit) => handler(path, init));
	vi.stubGlobal('fetch', fetch);
	return fetch;
}

describe('Settings → Sources and tokens', () => {
	it('lists both public doors and says when one was last used', async () => {
		stub(() => json(doors()));
		render(Page);

		await waitFor(() => expect(screen.getByRole('region', { name: 'iOS Shortcut' })).toBeTruthy());
		expect(screen.getByRole('region', { name: 'Telegram' }).textContent).toContain('Last used never');
		expect(screen.getAllByText('Active')).toHaveLength(2);
	});

	it('asks before rotating, then shows the new token once and drops it on close', async () => {
		const fetch = stub((path) =>
			path.endsWith('/rotate') ? json({ id: 'shortcut', token: 'brand-new-secret' }) : json(doors())
		);
		render(Page);
		await waitFor(() => screen.getByRole('region', { name: 'iOS Shortcut' }));

		const shortcut = screen.getByRole('region', { name: 'iOS Shortcut' });
		await fireEvent.click(shortcut.querySelector('button.btn.sm') as HTMLButtonElement);
		// Confirmation first: nothing has been sent to rotate yet.
		expect(screen.getByRole('dialog').textContent).toContain('stops working at once');
		expect(fetch.mock.calls.some(([path]) => String(path).endsWith('/rotate'))).toBe(false);

		await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Rotate' }));
		await waitFor(() => expect(screen.getByTestId('new-token').textContent).toBe('brand-new-secret'));

		await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Done' }));
		expect(screen.queryByRole('dialog')).toBeNull();
		expect(document.body.textContent).not.toContain('brand-new-secret');
	});

	it('warns when Telegram was not told about its new token', async () => {
		stub((path) => (path.endsWith('/rotate') ? json({ id: 'telegram', token: 'x', webhook: 'failed' }) : json(doors())));
		render(Page);
		await waitFor(() => screen.getByRole('region', { name: 'Telegram' }));

		await fireEvent.click(screen.getByRole('region', { name: 'Telegram' }).querySelector('button.btn.sm') as HTMLButtonElement);
		await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Rotate' }));

		await waitFor(() => expect(screen.getByRole('dialog').textContent).toContain('could not be told'));
	});

	it('revokes only after confirmation', async () => {
		const fetch = stub((path) => (path.endsWith('/revoke') ? json({ id: 'shortcut', revoked: true }) : json(doors())));
		render(Page);
		await waitFor(() => screen.getByRole('region', { name: 'iOS Shortcut' }));

		const revoke = screen.getByRole('region', { name: 'iOS Shortcut' }).querySelector('button.danger') as HTMLButtonElement;
		await fireEvent.click(revoke);
		expect(fetch.mock.calls.some(([path]) => String(path).endsWith('/revoke'))).toBe(false);
		await fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Revoke' }));

		await waitFor(() => expect(fetch.mock.calls.some(([path]) => String(path).endsWith('/shortcut/revoke'))).toBe(true));
	});

	it('offers to create a token for a door that is off, with no revoke', async () => {
		stub(() => json(doors(['active', 'revoked'])));
		render(Page);
		await waitFor(() => screen.getByRole('region', { name: 'iOS Shortcut' }));

		const shortcut = screen.getByRole('region', { name: 'iOS Shortcut' });
		expect(shortcut.textContent).toContain('Revoked');
		expect(shortcut.textContent).toContain('Create a token');
		expect(shortcut.querySelector('button.danger')).toBeNull();
	});

	it('says so when no Worker is connected', async () => {
		stub(() => json({ configured: false, doors: [] }));
		render(Page);

		await waitFor(() => expect(screen.getByText(/No Worker is connected/)).toBeTruthy());
	});
});
