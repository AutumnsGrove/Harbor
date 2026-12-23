import type { BrowserWorker } from '@cloudflare/puppeteer';
import puppeteer from '@cloudflare/puppeteer';

import {
	ARCHIVE_HTML_MAX_BYTES,
	ARCHIVE_PDF_MAX_BYTES,
	ARCHIVE_SCREENSHOT_MAX_BYTES,
	RENDER_CLOSE_TIMEOUT_MS,
	RENDER_NAV_TIMEOUT_MS,
	RENDER_STAGE_TIMEOUT_MS,
	RENDER_WAIT_AFTER_LOAD_MS,
	SCHEDULED_BROWSER_BUDGET_MS,
	SCREENSHOT_HEIGHT,
	SCREENSHOT_JPEG_QUALITY,
	SCREENSHOT_WIDTH,
} from './constants';
import type { Env } from './types';

// Phase 11's Worker-side archive renderer (design.md §11, plans/11).
//
// One synchronous Browser Rendering session per page: navigate, wait for
// client JS, then capture the requested artifacts — sanitised single-page HTML,
// a 1200×630 JPEG screenshot, and an on-demand A4 PDF. Each stage is
// independent so a failed screenshot does not lose the HTML (S4, 2026-12-23).
// Bytes are written straight to R2 under `archives/<item-id>/<kind>`; the
// potato stores the keys in its `archives` table, which stays authoritative.
// The `renders` rows here are transient proof for `/presign` and the sweep.

export type RenderKind = 'html' | 'screenshot' | 'pdf';

export interface RenderInput {
	item_id: string;
	url: string;
	kinds: RenderKind[];
	scheduled: boolean;
}

export type ArtifactResult =
	| { ok: true; key: string; bytes: number; sha256: string; ms: number }
	| { ok: false; error: string; ms: number };

export interface RenderResponse {
	item_id: string;
	url: string;
	content_hash: string;
	browser_ms: number;
	results: Partial<Record<RenderKind, ArtifactResult>>;
}

export type RenderOutcome =
	| { status: 200; body: RenderResponse }
	| { status: 429; body: { error: string; retry_after: number }; headers: Record<string, string> }
	| { status: 502; body: { error: string; detail: string } };

/** The subset of the Puppeteer page the route uses, so tests can fake it. */
export interface RenderPageLike {
	setViewport(view: { width: number; height: number }): Promise<unknown>;
	goto(url: string, options: { waitUntil: 'domcontentloaded'; timeout: number }): Promise<unknown>;
	content(): Promise<string>;
	screenshot(options: { type: 'jpeg'; quality: number }): Promise<Uint8Array | ArrayBuffer>;
	pdf(options: { format: 'A4'; printBackground: boolean }): Promise<Uint8Array | ArrayBuffer>;
	close(): Promise<unknown>;
}

export interface BrowserLike {
	newPage(): Promise<RenderPageLike>;
	close(): Promise<unknown>;
}

/** Tests inject a fake through `env.RENDER_LAUNCHER`; production uses BROWSER. */
export type RenderLauncher = (binding: unknown) => Promise<BrowserLike>;

export async function launchBrowser(binding: unknown): Promise<BrowserLike> {
	const browser = await puppeteer.launch(binding as BrowserWorker);
	return browser as unknown as BrowserLike;
}

const KIND_ORDER: RenderKind[] = ['html', 'screenshot', 'pdf'];

const CAPS: Record<RenderKind, number> = {
	html: ARCHIVE_HTML_MAX_BYTES,
	screenshot: ARCHIVE_SCREENSHOT_MAX_BYTES,
	pdf: ARCHIVE_PDF_MAX_BYTES,
};

const CONTENT_TYPES: Record<RenderKind, string> = {
	html: 'text/html; charset=utf-8',
	screenshot: 'image/jpeg',
	pdf: 'application/pdf',
};

export function archiveKey(itemId: string, kind: RenderKind): string {
	return `archives/${itemId}/${kind}`;
}

/** Turn the validated `render` body into the internal input with defaults. */
export function inputFrom(value: unknown): RenderInput {
	const body = value as { item_id: string; url: string; kinds?: RenderKind[]; scheduled?: boolean };
	return {
		item_id: body.item_id,
		url: body.url,
		kinds: body.kinds ? [...body.kinds] : ['html', 'screenshot'],
		scheduled: body.scheduled === true,
	};
}

function isPrivateIPv4(a: number, b: number, c: number, d: number): boolean {
	if ([a, b, c, d].some((x) => !Number.isInteger(x) || x < 0 || x > 255)) return true;
	if (a === 0 || a === 10 || a === 127) return true;
	if (a === 100 && b >= 64 && b <= 127) return true;
	if (a === 169 && b === 254) return true;
	if (a === 172 && b >= 16 && b <= 31) return true;
	if (a === 192 && b === 168) return true;
	return a >= 224;
}

function ipv6Hextets(host: string): number[] | null {
	const parts = host.toLowerCase().split('::');
	if (parts.length > 2) return null;
	const left = parts[0] ? parts[0].split(':') : [];
	const right = parts.length === 2 && parts[1] ? parts[1].split(':') : [];
	const parse = (chunk: string) => (/^[0-9a-f]{1,4}$/.test(chunk) ? parseInt(chunk, 16) : NaN);
	const leftNums = left.map(parse);
	const rightNums = right.map(parse);
	if ([...leftNums, ...rightNums].some((n) => !Number.isInteger(n))) return null;
	if (parts.length === 2) {
		const missing = 8 - (leftNums.length + rightNums.length);
		if (missing < 1) return null;
		return [...leftNums, ...Array<number>(missing).fill(0), ...rightNums];
	}
	return leftNums.length === 8 ? leftNums : null;
}

function isPrivateIPv6(host: string): boolean {
	const hextets = ipv6Hextets(host);
	if (!hextets) return true;
	const first = hextets[0]!;
	// ::/128 unspecified and ::1 loopback
	if (hextets.slice(0, 7).every((v) => v === 0) && (hextets[7] === 0 || hextets[7] === 1)) return true;
	// IPv4-mapped (::ffff:a.b.c.d) and IPv4-compatible (::a.b.c.d)
	if (hextets.slice(0, 5).every((v) => v === 0) && (hextets[5] === 0xffff || hextets[5] === 0)) {
		const hi = hextets[6]!;
		const lo = hextets[7]!;
		return isPrivateIPv4(hi >> 8, hi & 0xff, lo >> 8, lo & 0xff);
	}
	// fc00::/7 unique local, fe80::/10 link local, fec0::/10 site local, ff00::/8 multicast
	if ((first & 0xfe00) === 0xfc00) return true;
	if ((first & 0xffc0) === 0xfe80) return true;
	if ((first & 0xffc0) === 0xfec0) return true;
	if ((first & 0xff00) === 0xff00) return true;
	// ::/96 (deprecated IPv4-compatible) other than the above is not public
	if (hextets.slice(0, 6).every((v) => v === 0)) return true;
	return false;
}

/**
 * A page URL the render Worker may open: http(s) with a host, no credentials,
 * and no loopback/private address (IPv4 or IPv6). The potato token is the only
 * caller, but a render is an outbound fetch and does not get to be a confused
 * deputy.
 */
export function isRenderableURL(raw: string): boolean {
	let u: URL;
	try {
		u = new URL(raw);
	} catch {
		return false;
	}
	if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;
	if (!u.hostname || u.username || u.password) return false;
	const host = u.hostname.toLowerCase().replace(/\.$/, '');
	if (host.startsWith('[') && host.endsWith(']')) {
		return !isPrivateIPv6(host.slice(1, -1));
	}
	if (host === 'localhost' || host.endsWith('.localhost') || host.endsWith('.local') || host.endsWith('.internal')) return false;
	const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
	if (v4) return !isPrivateIPv4(Number(v4[1]), Number(v4[2]), Number(v4[3]), Number(v4[4]));
	return true;
}

/** The UTC day the budget is spent on, as YYYY-MM-DD. */
export function utcDay(ms: number): string {
	return new Date(ms).toISOString().slice(0, 10);
}

export function secondsUntilNextUtcDay(ms: number): number {
	const next = Date.UTC(new Date(ms).getUTCFullYear(), new Date(ms).getUTCMonth(), new Date(ms).getUTCDate() + 1);
	return Math.max(1, Math.ceil((next - ms) / 1000));
}

export async function scheduledBrowserMs(env: Env, day: string): Promise<number> {
	const row = await env.DB.prepare('SELECT scheduled_ms FROM browser_usage WHERE day = ?')
		.bind(day)
		.first<{ scheduled_ms: number }>();
	return row?.scheduled_ms ?? 0;
}

export async function addBrowserUsage(env: Env, day: string, ms: number, scheduled: boolean, nowSec: number): Promise<void> {
	const elapsed = Math.max(0, Math.round(ms));
	await env.DB.prepare(
		`INSERT INTO browser_usage (day, scheduled_ms, total_ms, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(day) DO UPDATE SET
		   scheduled_ms = scheduled_ms + excluded.scheduled_ms,
		   total_ms = total_ms + excluded.total_ms,
		   updated_at = excluded.updated_at`,
	)
		.bind(day, scheduled ? elapsed : 0, elapsed, nowSec)
		.run();
}

/** Is this key a current archive artifact the Worker wrote? */
export async function knownArchiveKey(env: Env, key: string): Promise<boolean> {
	const row = await env.DB.prepare('SELECT 1 AS ok FROM renders WHERE r2_key = ?')
		.bind(key)
		.first<{ ok: number }>();
	return row !== null;
}

export async function sha256HexBytes(bytes: Uint8Array): Promise<string> {
	const digest = await crypto.subtle.digest('SHA-256', bytes);
	return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, '0')).join('');
}

function bytesOf(value: Uint8Array | ArrayBuffer): Uint8Array {
	if (value instanceof Uint8Array) return value;
	if (value instanceof ArrayBuffer) return new Uint8Array(value);
	if (ArrayBuffer.isView(value)) {
		const view = value as ArrayBufferView;
		return new Uint8Array(view.buffer, view.byteOffset, view.byteLength);
	}
	throw new Error('renderer returned unexpected bytes');
}

function errorText(err: unknown): string {
	const message = err instanceof Error ? err.message : String(err);
	const clean = message.trim() || 'render failed';
	return clean.length > 200 ? clean.slice(0, 200) : clean;
}

async function withTimeout<T>(promise: Promise<T>, ms: number, what: string): Promise<T> {
	let timer: ReturnType<typeof setTimeout> | undefined;
	try {
		return await Promise.race([
			promise,
			new Promise<never>((_, reject) => {
				timer = setTimeout(() => reject(new Error(`${what} timed out`)), ms);
			}),
		]);
	} finally {
		if (timer !== undefined) clearTimeout(timer);
	}
}

function sleep(ms: number): Promise<void> {
	return new Promise((resolve) => setTimeout(resolve, ms));
}

const EVENT_ATTR = /[\s/]+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi;
const URL_ATTR = /([\s/]+(?:href|src|xlink:href|formaction|action|poster|data)\s*=\s*)(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gi;

/** Find the closing `>` of a tag using HTML attribute-state rules. */
function findTagEnd(html: string, start: number): number {
	type State =
		| 'tagName'
		| 'beforeAttr'
		| 'attrName'
		| 'afterAttrName'
		| 'beforeValue'
		| 'unquoted'
		| 'double'
		| 'single'
		| 'afterQuoted'
		| 'selfClosing';
	let state: State = 'tagName';
	let i = start;
	if (html[i] === '/') i++;
	while (i < html.length) {
		const ch = html[i]!;
		const ws = /\s/.test(ch);
		switch (state) {
			case 'tagName':
				if (ch === '>') return i;
				if (ws) state = 'beforeAttr';
				else if (ch === '/') state = 'selfClosing';
				i++;
				break;
			case 'beforeAttr':
				if (ws) {
					i++;
					break;
				}
				if (ch === '/' || ch === '>') {
					state = 'afterAttrName';
					break;
				}
				if (ch === '=') {
					// Unexpected '=' starts an attribute name (with '=' as its first char).
					state = 'attrName';
					i++;
					break;
				}
				state = 'attrName';
				break;
			case 'attrName':
				if (ws || ch === '/' || ch === '>') {
					state = 'afterAttrName';
					break;
				}
				if (ch === '=') state = 'beforeValue';
				i++;
				break;
			case 'afterAttrName':
				if (ws) {
					i++;
					break;
				}
				if (ch === '/') {
					state = 'selfClosing';
					i++;
					break;
				}
				if (ch === '=') {
					state = 'beforeValue';
					i++;
					break;
				}
				if (ch === '>') return i;
				state = 'attrName';
				break;
			case 'beforeValue':
				if (ws) {
					i++;
					break;
				}
				if (ch === '>') return i;
				if (ch === '"') {
					state = 'double';
					i++;
					break;
				}
				if (ch === "'") {
					state = 'single';
					i++;
					break;
				}
				state = 'unquoted';
				break;
			case 'unquoted':
				if (ch === '>') return i;
				if (ws) state = 'beforeAttr';
				i++;
				break;
			case 'double':
				if (ch === '"') state = 'afterQuoted';
				i++;
				break;
			case 'single':
				if (ch === "'") state = 'afterQuoted';
				i++;
				break;
			case 'afterQuoted':
				if (ws) {
					state = 'beforeAttr';
					i++;
					break;
				}
				if (ch === '/') {
					state = 'selfClosing';
					i++;
					break;
				}
				if (ch === '>') return i;
				state = 'beforeAttr';
				break;
			case 'selfClosing':
				if (ch === '>') return i;
				state = 'beforeAttr';
				break;
		}
	}
	return -1;
}

function decodeForScheme(value: string): string {
	const named: Record<string, string> = { colon: ':', tab: '\t', newline: '\n', nbsp: ' ' };
	return value
		.replace(/&#x([0-9a-f]+);?/gi, (_, hex: string) => {
			const cp = parseInt(hex, 16);
			return Number.isFinite(cp) && cp >= 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : '';
		})
		.replace(/&#(\d+);?/g, (_, dec: string) => {
			const cp = parseInt(dec, 10);
			return Number.isFinite(cp) && cp >= 0 && cp <= 0x10ffff ? String.fromCodePoint(cp) : '';
		})
		.replace(/&(colon|tab|newline|nbsp);/gi, (_, name: string) => named[name.toLowerCase()] ?? '');
}

function sanitizeTag(raw: string): string {
	let out = raw.replace(EVENT_ATTR, '');
	out = out.replace(URL_ATTR, (match, prefix: string, dq?: string, sq?: string, bare?: string) => {
		const value = dq ?? sq ?? bare ?? '';
		const normalised = decodeForScheme(value).replace(/[\u0000-\u0020]+/g, '').toLowerCase();
		if (normalised.startsWith('javascript:') || normalised.startsWith('vbscript:')) {
			return /(?:href|src)\s*=/.test(prefix) ? `${prefix}"#"` : '';
		}
		return match;
	});
	return out;
}

/**
 * Scripts, inline handlers and `javascript:` URLs are removed before HTML is
 * stored. The sandboxed viewer (`sandbox=""`, no scripts, isolated origin) is
 * the primary boundary; this keeps the archive itself inert even when opened
 * standalone from disk. Tags are scanned respecting quoted attribute values,
 * so a `>` inside an earlier attribute cannot hide a later handler.
 */
export function stripActiveContent(html: string): string {
	let out = '';
	let i = 0;
	while (i < html.length) {
		const lt = html.indexOf('<', i);
		if (lt === -1) {
			out += html.slice(i);
			break;
		}
		out += html.slice(i, lt);
		const rest = html.slice(lt);
		if (rest.startsWith('<!--')) {
			// Drop comments. HTML closes an empty comment at the first `>` (`<!-->`
			// and `<!--->`), not only at `-->`; treating those as `-->` comments
			// would copy a following <script> through.
			const after = lt + 4;
			let commentEnd = -1;
			if (html[after] === '>') commentEnd = after;
			else if (html.startsWith('->', after)) commentEnd = after + 1;
			else {
				const close = html.indexOf('-->', after);
				if (close !== -1) commentEnd = close + 2;
			}
			if (commentEnd === -1) break;
			i = commentEnd + 1;
			continue;
		}
		if (!/^<(\/?[a-zA-Z]|!|\?)/.test(rest)) {
			out += '<';
			i = lt + 1;
			continue;
		}
		const end = findTagEnd(html, lt + 1);
		if (end === -1) {
			// Unterminated tag: drop the remainder rather than risk copying an
			// attribute past a quote the tokenizer did not close.
			break;
		}
		const raw = html.slice(lt, end + 1);
		const nameMatch = /^<\/?\s*([a-zA-Z][a-zA-Z0-9:-]*)/.exec(raw);
		if (!nameMatch) {
			out += raw;
			i = end + 1;
			continue;
		}
		const tagName = nameMatch[1]!.toLowerCase();
		const closing = raw.startsWith('</');
		if (tagName === 'script') {
			if (closing || raw.endsWith('/>')) {
				i = end + 1;
				continue;
			}
			const closeRe = /<\/script\s*>/gi;
			closeRe.lastIndex = end + 1;
			const close = closeRe.exec(html);
			i = close ? closeRe.lastIndex : html.length;
			continue;
		}
		out += sanitizeTag(raw);
		i = end + 1;
	}
	return out;
}

async function storeArtifact(
	env: Env,
	input: RenderInput,
	kind: RenderKind,
	bytes: Uint8Array,
	nowSec: number,
): Promise<{ key: string; bytes: number; sha256: string }> {
	const key = archiveKey(input.item_id, kind);
	const object = await env.BUCKET.put(key, bytes, {
		httpMetadata: { contentType: CONTENT_TYPES[kind] },
		customMetadata: { item: input.item_id, kind },
	});
	if (!object) throw new Error('R2 refused the archive');
	const sha256 = await sha256HexBytes(bytes);
	await env.DB.prepare(
		`INSERT INTO renders (r2_key, item_id, kind, url, sha256, bytes, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(r2_key) DO UPDATE SET
		   item_id = excluded.item_id,
		   kind = excluded.kind,
		   url = excluded.url,
		   sha256 = excluded.sha256,
		   bytes = excluded.bytes,
		   updated_at = excluded.updated_at`,
	)
		.bind(key, input.item_id, kind, input.url, sha256, bytes.byteLength, nowSec, nowSec)
		.run();
	return { key, bytes: bytes.byteLength, sha256 };
}

async function captureStage(
	env: Env,
	input: RenderInput,
	kind: RenderKind,
	capture: () => Promise<Uint8Array>,
	nowSec: number,
): Promise<ArtifactResult> {
	const started = Date.now();
	try {
		const bytes = await withTimeout(capture(), RENDER_STAGE_TIMEOUT_MS, kind);
		if (bytes.byteLength > CAPS[kind]) {
			throw new Error(`${kind} is ${bytes.byteLength} bytes, cap ${CAPS[kind]}`);
		}
		const stored = await storeArtifact(env, input, kind, bytes, nowSec);
		return { ok: true, ...stored, ms: Date.now() - started };
	} catch (err) {
		return { ok: false, error: errorText(err), ms: Date.now() - started };
	}
}

/**
 * Render one URL in one session and write each requested artifact to R2.
 * Budget: a `scheduled` request is refused with 429 once the UTC day's
 * scheduled browser time has reached the 450 s line; every other request is
 * never blocked by that line (only the provider's own hard cap applies).
 */
export async function renderItem(env: Env, input: RenderInput, launch: RenderLauncher): Promise<RenderOutcome> {
	const nowMs = Date.now();
	const day = utcDay(nowMs);
	const nowSec = Math.floor(nowMs / 1000);

	if (input.scheduled) {
		const used = await scheduledBrowserMs(env, day);
		if (used >= SCHEDULED_BROWSER_BUDGET_MS) {
			const retryAfter = secondsUntilNextUtcDay(nowMs);
			return {
				status: 429,
				body: { error: 'daily scheduled browser budget spent', retry_after: retryAfter },
				headers: { 'retry-after': String(retryAfter) },
			};
		}
	}

	const started = Date.now();
	let browser: BrowserLike;
	try {
		browser = await withTimeout(launch(env.BROWSER), RENDER_STAGE_TIMEOUT_MS, 'browser launch');
	} catch (err) {
		const detail = errorText(err);
		if (/time limit exceeded|too many requests|\b429\b/i.test(detail)) {
			const retryAfter = secondsUntilNextUtcDay(Date.now());
			return {
				status: 429,
				body: { error: 'browser time limit exceeded for today', retry_after: retryAfter },
				headers: { 'retry-after': String(retryAfter) },
			};
		}
		return { status: 502, body: { error: 'browser launch failed', detail } };
	}

	const results: Partial<Record<RenderKind, ArtifactResult>> = {};
	try {
		let page: RenderPageLike | null = null;
		try {
			page = await withTimeout(browser.newPage(), RENDER_STAGE_TIMEOUT_MS, 'new page');
			await withTimeout(
				page.setViewport({ width: SCREENSHOT_WIDTH, height: SCREENSHOT_HEIGHT }),
				RENDER_STAGE_TIMEOUT_MS,
				'viewport',
			);
			let navError: string | null = null;
			try {
				await withTimeout(
					page.goto(input.url, { waitUntil: 'domcontentloaded', timeout: RENDER_NAV_TIMEOUT_MS }),
					RENDER_NAV_TIMEOUT_MS,
					'navigation',
				);
				await sleep(RENDER_WAIT_AFTER_LOAD_MS);
			} catch (err) {
				navError = errorText(err);
			}

			const requested = new Set(input.kinds);
			for (const kind of KIND_ORDER) {
				if (!requested.has(kind)) continue;
				if (navError !== null) {
					results[kind] = { ok: false, error: `navigation failed: ${navError}`, ms: 0 };
					continue;
				}
				if (kind === 'html') {
					results.html = await captureStage(
						env,
						input,
						'html',
						async () => new TextEncoder().encode(stripActiveContent(await page!.content())),
						nowSec,
					);
				} else if (kind === 'screenshot') {
					results.screenshot = await captureStage(
						env,
						input,
						'screenshot',
						async () => bytesOf(await page!.screenshot({ type: 'jpeg', quality: SCREENSHOT_JPEG_QUALITY })),
						nowSec,
					);
				} else {
					results.pdf = await captureStage(
						env,
						input,
						'pdf',
						async () => bytesOf(await page!.pdf({ format: 'A4', printBackground: true })),
						nowSec,
					);
				}
			}
		} finally {
			if (page) {
				await withTimeout(page.close(), RENDER_CLOSE_TIMEOUT_MS, 'page close').catch(() => undefined);
			}
		}
	} catch (err) {
		// A session-level failure before any stage still closes the browser in
		// the outer finally below; report every requested kind failed.
		for (const kind of KIND_ORDER) {
			if (input.kinds.includes(kind) && !results[kind]) {
				results[kind] = { ok: false, error: errorText(err), ms: 0 };
			}
		}
	} finally {
		await withTimeout(browser.close(), RENDER_CLOSE_TIMEOUT_MS, 'browser close').catch(() => undefined);
	}

	const browserMs = Math.max(0, Date.now() - started);
	try {
		await addBrowserUsage(env, day, browserMs, input.scheduled, Math.floor(Date.now() / 1000));
	} catch (err) {
		// Usage accounting is observability, never a reason to hide artifacts
		// that did land in R2.
		console.error(JSON.stringify({ level: 'error', message: 'browser usage not recorded', error: errorText(err) }));
	}

	const html = results.html;
	return {
		status: 200,
		body: {
			item_id: input.item_id,
			url: input.url,
			content_hash: html?.ok ? html.sha256 : '',
			browser_ms: browserMs,
			results,
		},
	};
}
