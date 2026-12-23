import { describe, expect, it } from 'vitest';

import manifestText from '../../static/manifest.webmanifest?raw';
import appHtml from '../app.html?raw';
import masterSvg from '../../../design/icon/harbor.svg?raw';
import maskableSvg from '../../../design/icon/harbor-maskable.svg?raw';
import {
	CACHE_PREFIX,
	SHELL,
	cacheName,
	fallbackCaches,
	precachePaths,
	route,
	staleCaches
} from './shell';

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

interface Options {
	method?: string;
	navigate?: boolean;
	range?: boolean;
	precached?: string[];
}

function ask(pathname: string, options: Options = {}) {
	return route({
		method: options.method ?? 'GET',
		pathname,
		navigate: options.navigate ?? false,
		range: options.range ?? false,
		precached: new Set(options.precached ?? [])
	});
}

// The house rule (homelab project-start §2.16, #115): the shell is precached and served
// cache-first, and data is never cached. The worker imports these decisions, so pinning them
// here pins the worker.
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

	it('holds the shell, every hashed file and every static file, once each', () => {
		const paths = precachePaths(
			['/_app/immutable/a.js'],
			['/favicon.svg', '/_app/immutable/a.js']
		);
		expect(paths).toEqual([SHELL, '/_app/immutable/a.js', '/favicon.svg']);
	});

	it('is versioned by the build, so a release gets a new cache and drops the old one', () => {
		expect(cacheName('build-a')).toBe(`${CACHE_PREFIX}build-a`);
		expect(cacheName('build-a')).not.toBe(cacheName('build-b'));
	});

	it('activation keeps the previous shell for still-open pages, and drops older ones', () => {
		// caches.keys() is in creation order, so the last other shell is the previous build's.
		const current = cacheName('new');
		const previous = cacheName('previous');
		const oldest = cacheName('oldest');
		expect(staleCaches([oldest, previous, current, 'another-app-cache'], current)).toEqual([oldest]);
	});

	it('serves a miss from the previous shell, never from a foreign cache', () => {
		expect(
			fallbackCaches(['other-app-cache', cacheName('previous'), cacheName('new')], cacheName('new'))
		).toEqual([cacheName('previous')]);
	});

	it('serves the shell for any navigation, however deep the route', () => {
		expect(ask('/', { navigate: true })).toBe('shell');
		expect(ask('/item/42', { navigate: true })).toBe('shell');
		expect(ask('/quick', { navigate: true })).toBe('shell');
	});

	it('serves the precached build files from the cache', () => {
		expect(ask('/favicon.svg', { precached: ['/favicon.svg'] })).toBe('asset');
		expect(
			ask('/_app/immutable/chunks/a.js', { precached: ['/_app/immutable/chunks/a.js'] }),
		).toBe('asset');
	});

	it('never caches the API or the health probe, so the library stays a live round trip', () => {
		for (const path of ['/api', '/api/items', '/api/items/42', '/healthz']) {
			expect(ask(path)).toBe('network');
			expect(ask(path, { navigate: true })).toBe('network');
			// Even a future mistake that puts one of them in the precache list cannot turn it into cache-first.
			expect(ask(path, { precached: [path] })).toBe('network');
		}
	});

	it('sends a chunk this build does not list to the previous cache, not the network', () => {
		// A page still open on the previous build asks for its own hashed chunk, which the new build no longer
		// lists — route() resolving that to 'network' is what made the kept previous cache unreachable.
		const oldChunk = '/_app/immutable/chunks/old-build.js';
		expect(ask(oldChunk)).toBe('previous');
		expect(ask(oldChunk, { precached: ['/_app/immutable/chunks/new-build.js'] })).toBe('previous');
		// Writes and ranges are still never answered from a cache.
		expect(ask(oldChunk, { method: 'POST' })).toBe('network');
		expect(ask(oldChunk, { range: true })).toBe('network');
	});

	it('leaves everything else to the network, including writes and ranges', () => {
		expect(ask('/api/items', { method: 'POST' })).toBe('network');
		expect(ask('/favicon.svg', { method: 'POST', precached: ['/favicon.svg'] })).toBe('network');
		// A range request cannot be answered from a cache that holds only whole files, even for a precached one.
		expect(ask('/favicon.svg', { range: true, precached: ['/favicon.svg'] })).toBe('network');
		expect(ask('/service-worker.js')).toBe('network');
		expect(ask('/item/42')).toBe('network');
	});

	it('precaches the build lists and the shell, and never writes a response into a cache', () => {
		expect(shellWorker).toMatch(/\$app\/manifest/);
		expect(shellWorker).toMatch(/precachePaths\(/);
		expect(shellWorker).not.toMatch(/\.put\(/);
	});

	it('answers a previous chunk from the older cache before the network', () => {
		expect(shellWorker).toMatch(/decision !== 'previous'/);
		expect(shellWorker).toMatch(/fallbackCaches\(/);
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
