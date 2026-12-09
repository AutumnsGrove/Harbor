import { describe, expect, it } from 'vitest';

import manifestText from '../../static/manifest.webmanifest?raw';
import appHtml from '../app.html?raw';

// plans/04 test 8 — the manifest is installable and carries the Android share
// target, and nothing registers a service worker.

const manifest = JSON.parse(manifestText) as {
	name: string;
	short_name: string;
	start_url: string;
	display: string;
	icons: { src: string; sizes: string; type: string; purpose?: string }[];
	share_target: { action: string; method: string; enctype: string; params: Record<string, string> };
};

const staticFiles = import.meta.glob('/static/**/*', { query: '?url', import: 'default' });

describe('the web manifest', () => {
	it('has what an installable app needs', () => {
		expect(manifest.name).toBe('Harbor');
		expect(manifest.short_name).toBeTruthy();
		expect(manifest.start_url).toBe('/');
		expect(manifest.display).toBe('standalone');
	});

	it('has icons of at least 192 and 512, and a maskable one of each', () => {
		const png = manifest.icons.filter((icon) => icon.type === 'image/png');
		for (const purpose of ['any', 'maskable']) {
			const sizes = png.filter((icon) => icon.purpose === purpose).map((icon) => icon.sizes);
			expect(sizes, purpose).toEqual(expect.arrayContaining(['192x192', '512x512']));
		}
	});

	it('points every icon at a file that exists', () => {
		for (const icon of manifest.icons) {
			expect(Object.keys(staticFiles), icon.src).toContain(`/static${icon.src}`);
		}
	});

	it('has a share target that posts the form to the library as multipart', () => {
		const target = manifest.share_target;
		expect(target.method).toBe('POST');
		expect(target.enctype).toBe('multipart/form-data');
		expect(target.action).toBe('/api/items');
		expect(target.params).toEqual({ title: 'title', text: 'text', url: 'url' });
	});

	it('is linked from the shell', () => {
		expect(appHtml).toContain('manifest.webmanifest');
	});
});

describe('service workers', () => {
	// A service worker would need a decision about offline and cache invalidation;
	// design.md §9 says there is none, so adding one "for offline" must fail here.
	const sources = import.meta.glob(['/src/**/*.{ts,svelte,html}', '!/src/**/*.test.ts'], {
		query: '?raw',
		import: 'default',
		eager: true
	}) as Record<string, string>;

	it('are not registered anywhere in the source', () => {
		const files = Object.entries(sources);
		expect(files.length).toBeGreaterThan(10);
		for (const [file, text] of files) {
			expect(text, file).not.toMatch(/serviceWorker/);
		}
	});

	it('have no file in the source or static directories', () => {
		const names = [...Object.keys(staticFiles), ...Object.keys(sources)];
		expect(names.filter((name) => /service-worker|sw\.js/.test(name))).toEqual([]);
	});
});
