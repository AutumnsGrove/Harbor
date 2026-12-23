import { describe, expect, it } from 'vitest';

import manifestText from '../../static/manifest.webmanifest?raw';
import appHtml from '../app.html?raw';
import masterSvg from '../../../design/icon/harbor.svg?raw';
import maskableSvg from '../../../design/icon/harbor-maskable.svg?raw';
import { shellConformance } from '@autumnsgrove/shell/conformance';
import { policy } from './shell';

// plans/04 test 8 — the manifest is installable and carries the Android share
// target; the shell cache and its icon half are the house rule from homelab
// project-start §2.16 (#114, #115): every icon the manifest names exists at the
// size it claims, maskable art has its own entries, the one file iOS reads for
// the Home Screen is linked from the head, and the shell is precached while
// every answer stays a live round trip.

const manifest = JSON.parse(manifestText) as {
	name: string;
	short_name: string;
	start_url: string;
	display: string;
	icons: { src: string; sizes: string; type: string; purpose?: string }[];
	share_target: { action: string; method: string; enctype: string; params: Record<string, string> };
};

const staticFiles = import.meta.glob('/static/**/*', { query: '?url', import: 'default' });

// The PNGs themselves, as data URLs, so the test can read each one's real size.
const pngs = import.meta.glob('/static/*.png', {
	query: '?inline',
	import: 'default',
	eager: true
}) as Record<string, string>;

// A PNG's width and height are the first two fields of its IHDR chunk:
// big-endian, at bytes 16 and 20, straight after the signature and chunk header.
function pngSize(src: string): string {
	const dataUrl = pngs[`/static${src}`];
	if (!dataUrl) throw new Error(`no such png: ${src}`);
	const bytes = Uint8Array.from(atob(dataUrl.slice(dataUrl.indexOf(',') + 1)), (c) => c.charCodeAt(0));
	const view = new DataView(bytes.buffer);
	return `${view.getUint32(16)}x${view.getUint32(20)}`;
}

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

	it('names every PNG icon at the size the file really is', () => {
		for (const icon of manifest.icons.filter((icon) => icon.type === 'image/png')) {
			expect(pngSize(icon.src), icon.src).toBe(icon.sizes);
		}
	});

	it('never combines any and maskable on one entry', () => {
		for (const icon of manifest.icons) {
			expect(icon.purpose ?? 'any', icon.src).toMatch(/^(any|maskable)$/);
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

	it('links the 180 px touch icon, the only file iOS reads for the Home Screen', () => {
		expect(appHtml).toMatch(/<link rel="apple-touch-icon" href="%sveltekit.assets%\/apple-touch-icon.png"/);
		expect(pngSize('/apple-touch-icon.png')).toBe('180x180');
	});

	it('has a maskable master that differs from the master only in its framing', () => {
		// The maskable set is the same drawing framed tighter, so the docks and the lamp sit inside the
		// central 80% circle. Anything else that differs is the two drifting apart.
		const unframed = (svg: string) => svg.replace(/<g id="frame" transform="[^"]*">/, '<g id="frame">');
		expect(maskableSvg).not.toBe(masterSvg);
		expect(unframed(maskableSvg)).toBe(unframed(masterSvg));
	});

	it('has the whole house icon set, rendered from one master', () => {
		for (const file of [
			'favicon.svg',
			'favicon-32.png',
			'apple-touch-icon.png',
			'icon-192.png',
			'icon-512.png',
			'maskable-192.png',
			'maskable-512.png'
		]) {
			expect(Object.keys(staticFiles), file).toContain(`/static/${file}`);
		}
		expect(pngSize('/favicon-32.png')).toBe('32x32');
	});
});

// The house rule (homelab project-start §2.16, #115): the shell is precached and served
// cache-first, and data is never cached. The decisions and the worker live in the house package
// (`@autumnsgrove/shell`), and its conformance kit is that rule as cases run against Harbor's own
// policy — so every app is held to the same ones instead of each keeping a hand-typed copy. What is
// Harbor's alone stays pinned here: its data paths, that SvelteKit registers the one worker, and the
// kit 3 wiring that hands the build lists and the shell digest to the factory.
const shellWorker = Object.values(
	import.meta.glob('../service-worker/index.ts', { query: '?raw', import: 'default', eager: true })
)[0] as string;

describe('the shell cache', () => {
	const sources = import.meta.glob(['/src/**/*.{ts,svelte,html}', '!/src/**/*.test.ts'], {
		query: '?raw',
		import: 'default',
		eager: true
	}) as Record<string, string>;

	it('has the one worker SvelteKit registers, and no second registration of its own', () => {
		const files = Object.entries(sources);
		expect(files.length).toBeGreaterThan(10);
		for (const [file, text] of files) {
			expect(text, file).not.toMatch(/serviceWorker\.register/);
		}
		expect(Object.keys(sources)).toContain('/src/service-worker/index.ts');
	});

	for (const { name, fn } of shellConformance(policy)) it(name, fn);

	it('names the API and the health probe as Harbor data, so the library stays a live round trip', () => {
		expect(policy.cachePrefix).toBe('harbor-shell-');
		expect([...policy.dataPaths].sort()).toEqual(['/api', '/healthz']);
	});

	it('hands the kit 3 build lists and the digest to the house factory, and writes no cache of its own', () => {
		expect(shellWorker).toMatch(/\$app\/manifest/);
		expect(shellWorker).toMatch(/from '\$app\/env'/);
		expect(shellWorker).toMatch(/shellWorker\(\{/);
		expect(shellWorker).not.toMatch(/\.put\(/);
	});
});

// A stylesheet's ?raw import is blanked under vitest unless the config lets it through.
const appCss = Object.values(
	import.meta.glob('../app.css', { query: '?raw', import: 'default', eager: true })
)[0] as string;

describe('the installed app on a phone', () => {
	it('runs under the status bar and says so', () => {
		expect(appHtml).toContain('viewport-fit=cover');
		expect(appHtml).toContain(
			'name="apple-mobile-web-app-status-bar-style" content="black-translucent"'
		);
	});

	it('starts everything below the status bar, so the top bar can be tapped', () => {
		// the shell, the sticky bar, and the two fixed top-anchored controls
		expect(appCss).toMatch(/\.app \{[^}]*padding-top: env\(safe-area-inset-top\)/);
		expect(appCss).toMatch(/\.top \{[^}]*top: env\(safe-area-inset-top\)/);
		expect(appCss).toMatch(
			/\.search-dock \{[^}]*top: calc\(12px \+ env\(safe-area-inset-top\)\)/
		);
		expect(appCss).toMatch(/\.drawer \{[^}]*top: calc\(76px \+ env\(safe-area-inset-top\)\)/);
	});
});
