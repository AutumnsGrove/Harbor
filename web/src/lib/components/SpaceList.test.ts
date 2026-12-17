// @vitest-environment jsdom
import { cleanup, fireEvent, render } from '@testing-library/svelte';
import { afterEach, describe, expect, it, vi } from 'vitest';

const { goto } = vi.hoisted(() => ({ goto: vi.fn(async () => undefined) }));

vi.mock('$app/navigation', () => ({ goto }));
vi.mock('$app/state', () => ({ page: { url: new URL('http://localhost/') } }));

import { shelf } from '#lib/shelf.svelte';

import SpaceList from './SpaceList.svelte';

afterEach(() => {
	cleanup();
	vi.unstubAllGlobals();
	goto.mockClear();
	shelf.space = '';
	shelf.sidebarOpen = false;
});

const json = (body: unknown, status = 200) =>
	new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

const spaces = () => [
	{ id: 'lab', name: 'Homelab', kind: 'saved', rule: {}, count: 88, icon: 'server', groupId: 'g1' },
	{ id: 'later', slug: 'read-later', name: 'Read later', kind: 'manual', rule: {}, count: 14, groupId: 'g1' },
	{ id: 'loose', name: 'Loose space', kind: 'manual', rule: {}, count: 2 }
];
const groups = () => [{ id: 'g1', name: 'Tech', position: 0 }];

function stubApi() {
	const calls: Array<{ path: string; method: string; body?: string }> = [];
	const fetch = vi.fn(async (path: string, init?: RequestInit) => {
		const method = init?.method ?? 'GET';
		calls.push({ path, method, body: init?.body as string | undefined });
		if (path.startsWith('/api/spaces?')) return json({ spaces: [], groups: [] });
		if (path === '/api/spaces') return json({ spaces: spaces(), groups: groups() });
		if (path === '/api/status') return json({ items_total: 1478 });
		if (path.startsWith('/api/space-groups/g1') && method === 'PATCH') {
			return json({ group: { id: 'g1', name: 'Tech & tools', position: 0 } });
		}
		return json({});
	});
	vi.stubGlobal('fetch', fetch);
	return calls;
}

// plans/14-quiet-chrome.md test 7: one grouped list for the phone screen and the
// desktop drawer — Everything first, groups in order, collapse, rename.
describe('SpaceList', () => {
	it('renders Everything first, then the groups, counts and an Ungrouped section', async () => {
		stubApi();
		const { container } = render(SpaceList);
		await vi.waitFor(() => expect(container.querySelector('.srow-main')).not.toBeNull());

		const rows = [...container.querySelectorAll('.srow-main')].map((node) =>
			node.textContent?.replace(/\s+/g, ' ').trim()
		);
		expect(rows[0]).toContain('Everything');
		expect(rows[0]).toContain('1,478');
		expect(rows[1]).toContain('Homelab');
		expect(rows[1]).toContain('88');
		expect(rows[2]).toContain('Read later');
		expect(rows[3]).toContain('Loose space');
		expect(container.textContent).toContain('Tech');
		expect(container.textContent).toContain('Ungrouped');
		// The curated icon is drawn, not the folder fallback.
		expect(container.querySelector('.srow-ic svg')).not.toBeNull();
	});

	it('collapses a group and picks a Space on tap', async () => {
		stubApi();
		const { container } = render(SpaceList);
		await vi.waitFor(() => expect(container.querySelector('.shelf-gtoggle')).not.toBeNull());

		const toggle = container.querySelector('.shelf-gtoggle') as HTMLButtonElement;
		expect(toggle.getAttribute('aria-expanded')).toBe('true');
		await fireEvent.click(toggle);
		expect(toggle.getAttribute('aria-expanded')).toBe('false');
		expect(container.textContent).not.toContain('Homelab');

		const homelab = [...container.querySelectorAll('.srow-main')].find((row) =>
			row.textContent?.includes('Homelab')
		) as HTMLButtonElement | undefined;
		// Expand again and pick it.
		await fireEvent.click(toggle);
		const row = [...container.querySelectorAll('.srow-main')].find((r) => r.textContent?.includes('Homelab')) as HTMLButtonElement;
		expect(row).toBeDefined();
		void homelab;
		await fireEvent.click(row);
		expect(shelf.space).toBe('lab');
		expect(shelf.sidebarOpen).toBe(false);
		// Already on Home in this mock, so picking just sets the shelf state.
		expect(goto).not.toHaveBeenCalled();
	});

	it('renames a group through one PATCH with the trimmed name', async () => {
		const calls = stubApi();
		const { container } = render(SpaceList, { edit: true });
		await vi.waitFor(() => expect(container.querySelector('.shelf-gname')).not.toBeNull());

		const input = container.querySelector('.shelf-gname') as HTMLInputElement;
		input.value = '  Tech & tools  ';
		await fireEvent.change(input);

		const patch = calls.find((call) => call.method === 'PATCH');
		expect(patch).toBeDefined();
		expect(patch?.path).toBe('/api/space-groups/g1');
		expect(JSON.parse(patch?.body ?? '{}')).toEqual({ name: 'Tech & tools' });
	});
});
