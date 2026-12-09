import fc from 'fast-check';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { call, env, incomingObjects, now, resetAll, seedTokens, TOKENS } from './helpers';

const OWNER = 4242;
const SECRET = { 'x-telegram-bot-api-secret-token': TOKENS.telegram };
const MB = 1024 * 1024;

interface Fake {
	files: Map<string, { bytes: number; declared?: number }>;
	replies: string[];
	downloads: string[];
	getFileFails: boolean;
}

let fake: Fake;

/** The Bot API, as far as the door uses it: getFile, the file download and sendMessage. */
function mockTelegram() {
	fake = { files: new Map(), replies: [], downloads: [], getFileFails: false };
	vi.spyOn(globalThis, 'fetch').mockImplementation(async (input, init) => {
		const url = new URL(String(input));
		if (url.pathname.endsWith('/sendMessage')) {
			fake.replies.push(JSON.parse(String(init?.body)).text);
			return new Response('{"ok":true}');
		}
		if (url.pathname.endsWith('/getFile')) {
			const id = url.searchParams.get('file_id') ?? '';
			const file = fake.files.get(id);
			if (fake.getFileFails || !file) return new Response('{"ok":false}', { status: 400 });
			const result: Record<string, unknown> = { file_id: id, file_path: `files/${id}` };
			if (file.declared !== undefined) result.file_size = file.declared;
			return new Response(JSON.stringify({ ok: true, result }));
		}
		if (url.pathname.includes('/file/')) {
			const id = url.pathname.split('/').pop()!;
			fake.downloads.push(id);
			return new Response(new Uint8Array(fake.files.get(id)!.bytes).fill(7));
		}
		throw new Error(`unexpected fetch ${url}`);
	});
}

function file(id: string, bytes: number, declared: number | undefined = bytes) {
	fake.files.set(id, { bytes, declared });
}

function base(updateId: number, messageId = updateId * 10) {
	return { update_id: updateId, message: { message_id: messageId, from: { id: OWNER }, chat: { id: OWNER, type: 'private' }, date: 1 } as Record<string, unknown> };
}

function photo(updateId: number, opts: { fileId?: string; group?: string; caption?: string; messageId?: number } = {}) {
	const u = base(updateId, opts.messageId);
	const fileId = opts.fileId ?? `photo-${updateId}`;
	u.message.photo = [
		{ file_id: `${fileId}-small`, file_size: 10 },
		{ file_id: fileId, file_size: 2048 },
	];
	if (opts.group) u.message.media_group_id = opts.group;
	if (opts.caption) u.message.caption = opts.caption;
	return u;
}

function document(updateId: number, opts: { fileId?: string; name?: string; mime?: string; size?: number; caption?: string }) {
	const u = base(updateId);
	u.message.document = {
		file_id: opts.fileId ?? `doc-${updateId}`,
		file_name: opts.name ?? 'paper.pdf',
		mime_type: opts.mime ?? 'application/pdf',
		...(opts.size !== undefined ? { file_size: opts.size } : {}),
	};
	if (opts.caption) u.message.caption = opts.caption;
	return u;
}

const hook = (update: unknown) => call('POST', '/telegram/webhook', { body: JSON.stringify(update), headers: SECRET });

async function jobs() {
	const { results } = await env.DB.prepare('SELECT * FROM jobs ORDER BY created_at, id').all<Record<string, unknown>>();
	return results;
}
async function blobs() {
	const { results } = await env.DB.prepare('SELECT * FROM blobs ORDER BY job_id, n').all<Record<string, unknown>>();
	return results;
}

beforeEach(async () => {
	await resetAll();
	await seedTokens();
	mockTelegram();
});
afterEach(() => vi.restoreAllMocks());

describe('telegram media: single files', () => {
	it('stores a photo in R2 under incoming/<job>/<message_id> and queues an upload job', async () => {
		file('photo-1', 2048);
		const r = await hook(photo(1, { caption: 'the harbour at dusk' }));
		expect(r.res.status).toBe(200);
		const [job] = await jobs();
		expect(job).toMatchObject({ source: 'telegram', kind: 'upload', note: 'the harbour at dusk', group_key: null, status: 'queued' });
		const [blob] = await blobs();
		expect(blob).toMatchObject({ job_id: job!.id, n: 10, content_type: 'image/jpeg', bytes: 2048, r2_key: `incoming/${job!.id}/10` });
		expect(await incomingObjects()).toEqual([`incoming/${job!.id}/10`]);
		expect(fake.replies).toEqual(['saved']);
	});

	it('takes the largest size of a photo', async () => {
		file('photo-1', 2048);
		await hook(photo(1));
		expect(fake.downloads).toEqual(['photo-1']);
	});

	it('stores a document with its filename as the title and its mime type', async () => {
		file('doc-2', 5000);
		await hook(document(2, { name: 'paper.pdf', caption: 'for the reading list' }));
		const [job] = await jobs();
		expect(job).toMatchObject({ kind: 'upload', title: 'paper.pdf', note: 'for the reading list' });
		expect(JSON.parse(job!.payload_json as string)).toMatchObject({ filename: 'paper.pdf', chat_id: OWNER });
		const [blob] = await blobs();
		expect(blob).toMatchObject({ content_type: 'application/pdf', bytes: 5000 });
	});

	it('tells the owner when a file type is not supported, and stores nothing', async () => {
		file('doc-3', 100);
		await hook(document(3, { mime: 'application/zip', name: 'x.zip' }));
		expect(fake.replies).toEqual(["that file type isn't supported yet"]);
		expect(await jobs()).toEqual([]);
		expect(await incomingObjects()).toEqual([]);
		expect(fake.downloads).toEqual([]);
	});

	it('rejects a 21 MB document with a reply naming the 20 MB limit, no job and no orphan', async () => {
		file('doc-4', 21 * MB);
		await hook(document(4, { size: 21 * MB }));
		expect(fake.replies).toHaveLength(1);
		expect(fake.replies[0]).toContain('20 MB');
		expect(await jobs()).toEqual([]);
		expect(await incomingObjects()).toEqual([]);
		expect(fake.downloads).toEqual([]);
	});

	it('does not trust a missing or understated size: the downloaded bytes are what count', async () => {
		file('doc-5', 21 * MB, 1000);
		await hook(document(5, {}));
		expect(fake.replies[0]).toContain('20 MB');
		expect(await jobs()).toEqual([]);
		expect(await incomingObjects()).toEqual([]);
	});

	it('says so when the file cannot be fetched, and keeps nothing', async () => {
		file('photo-6', 100);
		fake.getFileFails = true;
		const r = await hook(photo(6));
		expect(r.res.status).toBe(200);
		expect(fake.replies).toHaveLength(1);
		expect(fake.replies[0]).not.toBe('saved');
		expect(await jobs()).toEqual([]);
	});

	it('does not download again for a retried update', async () => {
		file('photo-7', 100);
		const u = photo(7);
		await hook(u);
		await hook(u);
		expect(await jobs()).toHaveLength(1);
		expect(await blobs()).toHaveLength(1);
		expect(fake.downloads).toHaveLength(1);
		expect(fake.replies).toEqual(['saved']);
	});

	it('is not claimable by the link/note-only potato, but is by one that asks for uploads', async () => {
		file('photo-8', 100);
		await hook(photo(8));
		const linkOnly = await call('POST', '/jobs/claim?kinds=link,note', { token: TOKENS.potato });
		expect(linkOnly.json<{ jobs: unknown[] }>().jobs).toEqual([]);
		const all = await call('POST', '/jobs/claim', { token: TOKENS.potato });
		expect(all.json<{ jobs: { blobs: unknown[] }[] }>().jobs).toHaveLength(1);
	});
});

describe('telegram media: albums', () => {
	it('folds three photos with one media_group_id into one job with three blobs', async () => {
		for (const n of [1, 2, 3]) file(`photo-${n}`, 100 * n);
		for (const n of [1, 2, 3]) await hook(photo(n, { group: 'g1', caption: n === 1 ? 'trip' : undefined }));
		const all = await jobs();
		expect(all).toHaveLength(1);
		expect(all[0]!.group_key).toBe(`${OWNER}:g1`);
		expect(all[0]!.note).toBe('trip');
		const rows = await blobs();
		expect(rows.map((b) => b.n)).toEqual([10, 20, 30]);
		expect(new Set(rows.map((b) => b.r2_key)).size).toBe(3);
		expect(rows.map((b) => b.bytes)).toEqual([100, 200, 300]);
		expect(await incomingObjects()).toHaveLength(3);
	});

	it('sends one reply per album, not one per file', async () => {
		for (const n of [1, 2, 3]) file(`photo-${n}`, 100);
		for (const n of [1, 2, 3]) await hook(photo(n, { group: 'g1' }));
		expect(fake.replies).toEqual(['saved']);
	});

	it('holds an album for the hold window after its last file, and not an ordinary save', async () => {
		file('photo-1', 100);
		await hook(photo(1, { group: 'g1' }));
		await call('POST', '/save', { token: TOKENS.shortcut, body: '{"link":"https://example.com/ordinary"}' });
		const first = await call('POST', '/jobs/claim', { token: TOKENS.potato });
		const claimed = first.json<{ jobs: { group_key: string | null }[] }>().jobs;
		expect(claimed.map((j) => j.group_key)).toEqual([null]);

		await env.DB.prepare('UPDATE jobs SET touched_at = ? WHERE group_key IS NOT NULL').bind(now() - 30).run();
		const later = await call('POST', '/jobs/claim', { token: TOKENS.potato });
		expect(later.json<{ jobs: { group_key: string | null }[] }>().jobs.map((j) => j.group_key)).toEqual([`${OWNER}:g1`]);
	});

	it('a later file keeps the album held', async () => {
		file('photo-1', 100);
		file('photo-2', 100);
		await hook(photo(1, { group: 'g1' }));
		await env.DB.prepare('UPDATE jobs SET touched_at = ?').bind(now() - 30).run();
		await hook(photo(2, { group: 'g1' }));
		const claim = await call('POST', '/jobs/claim', { token: TOKENS.potato });
		expect(claim.json<{ jobs: unknown[] }>().jobs).toEqual([]);
	});

	it('keeps two albums arriving at once apart', async () => {
		for (const n of [1, 2, 3, 4]) file(`photo-${n}`, 100);
		await Promise.all([
			hook(photo(1, { group: 'a' })),
			hook(photo(2, { group: 'b' })),
			hook(photo(3, { group: 'a' })),
			hook(photo(4, { group: 'b' })),
		]);
		const all = await jobs();
		expect(all.map((j) => j.group_key).sort()).toEqual([`${OWNER}:a`, `${OWNER}:b`]);
		for (const job of all) {
			const mine = (await blobs()).filter((b) => b.job_id === job.id);
			expect(mine).toHaveLength(2);
			for (const b of mine) expect(String(b.r2_key).startsWith(`incoming/${job.id}/`)).toBe(true);
		}
		expect(fake.replies).toEqual(['saved', 'saved']);
	});

	it('yields three distinct blobs whatever order three concurrent updates arrive in', async () => {
		await fc.assert(
			fc.asyncProperty(fc.constantFrom(...permutations([1, 2, 3])), async (order) => {
				await resetAll();
				await seedTokens();
				mockTelegram();
				for (const n of [1, 2, 3]) file(`photo-${n}`, 50 + n);
				const results = await Promise.all(order.map((n) => hook(photo(n, { group: 'g' }))));
				expect(results.map((r) => r.res.status)).toEqual([200, 200, 200]);
				expect(await jobs()).toHaveLength(1);
				const rows = await blobs();
				expect(rows.map((b) => b.n)).toEqual([10, 20, 30]);
				expect(new Set(rows.map((b) => b.r2_key)).size).toBe(3);
				expect(fake.replies).toEqual(['saved']);
				return true;
			}),
			{ numRuns: 12 },
		);
	});
});

function permutations<T>(items: T[]): T[][] {
	if (items.length <= 1) return [items];
	return items.flatMap((x, i) => permutations([...items.slice(0, i), ...items.slice(i + 1)]).map((rest) => [x, ...rest]));
}

describe('telegram media: external call limits', () => {
	it('gives every outbound Telegram call a timeout signal', async () => {
		file('photo-1', 100);
		const spy = vi.mocked(globalThis.fetch);
		await hook(photo(1));
		const calls = spy.mock.calls.map(([input, init]) => [new URL(String(input)).pathname.split('/').pop(), init?.signal]);
		expect(calls.map(([name]) => name).sort()).toEqual(['getFile', 'photo-1', 'sendMessage']);
		for (const [name, signal] of calls) expect(signal, String(name)).toBeInstanceOf(AbortSignal);
	});

	it('stops reading a download at the cap even when it never says how long it is', async () => {
		let pulled = 0;
		vi.mocked(globalThis.fetch).mockImplementation(async (input, init) => {
			const url = new URL(String(input));
			if (url.pathname.endsWith('/sendMessage')) {
				fake.replies.push(JSON.parse(String(init?.body)).text);
				return new Response('{"ok":true}');
			}
			if (url.pathname.endsWith('/getFile')) {
				return new Response(JSON.stringify({ ok: true, result: { file_path: 'files/endless' } }));
			}
			// No Content-Length, and no end: a body that would fill memory if it were read whole.
			const chunk = new Uint8Array(MB);
			return new Response(
				new ReadableStream({
					pull(controller) {
						pulled++;
						controller.enqueue(chunk);
					},
				}),
			);
		});
		await hook(document(9, {}));
		expect(fake.replies).toHaveLength(1);
		expect(fake.replies[0]).toContain('20 MB');
		// Backpressure may read a little ahead, but never anywhere near unbounded.
		expect(pulled).toBeLessThan(30);
		expect(await jobs()).toEqual([]);
		expect(await incomingObjects()).toEqual([]);
	});
});
