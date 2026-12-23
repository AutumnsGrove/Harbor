import { beforeEach, describe, expect, it } from 'vitest';
import { PRESIGN_TTL_SECONDS } from '../src/constants';
import type { Env } from '../src/types';
import { call, env, resetAll, seedJob, seedTokens, TOKENS } from './helpers';

beforeEach(async () => {
	await resetAll();
	await seedTokens();
});

function configured(): Env {
	return {
		...(env as unknown as Env),
		R2_ACCOUNT_ID: 'abc123account',
		R2_BACKUPS_BUCKET: 'harbor-backups',
		R2_ACCESS_KEY_ID: 'AKIDEXAMPLE',
		R2_SECRET_ACCESS_KEY: 'secret-do-not-log',
	} as Env;
}

describe('presign', () => {
	it('signs a known key for a short, bounded time', async () => {
		const id = await seedJob({ kind: 'upload', withBlob: true });
		const before = Math.floor(Date.now() / 1000);
		const res = await call('GET', `/presign?key=incoming/${id}/0`, { token: TOKENS.potato, env: configured() });
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{ url: string; expires_at: number }>();
		const url = new URL(body.url);
		expect(url.host).toBe('abc123account.r2.cloudflarestorage.com');
		expect(url.pathname).toBe(`/harbor-intake/incoming/${id}/0`);
		expect(url.searchParams.get('X-Amz-Expires')).toBe(String(PRESIGN_TTL_SECONDS));
		expect(url.searchParams.get('X-Amz-Signature')).toBeTruthy();
		expect(url.searchParams.get('X-Amz-Algorithm')).toBe('AWS4-HMAC-SHA256');
		expect(PRESIGN_TTL_SECONDS).toBeLessThanOrEqual(300);
		expect(body.expires_at).toBeGreaterThanOrEqual(before + PRESIGN_TTL_SECONDS - 2);
		expect(body.expires_at).toBeLessThanOrEqual(before + PRESIGN_TTL_SECONDS + 2);
	});

	it('refuses a key no job points at', async () => {
		const res = await call('GET', '/presign?key=incoming/not-a-job/0', { token: TOKENS.potato, env: configured() });
		expect(res.res.status).toBe(404);
	});

	it('signs a backup with no D1 row, because its name is the proof', async () => {
		const res = await call('GET', '/presign?key=backups/harbor-2026-11-24T03-10-00Z.db.zst', {
			token: TOKENS.potato,
			env: configured(),
		});
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{ url: string; expires_at: number }>();
		// The snapshot's own bucket. Signing it against the intake bucket is a 404
		// that looks like a missing backup (found while wiring #54's restore).
		expect(new URL(body.url).pathname).toBe('/harbor-backups/backups/harbor-2026-11-24T03-10-00Z.db.zst');
		expect(new URL(body.url).searchParams.get('X-Amz-Signature')).toBeTruthy();
	});

	it('signs an archive key for download with a content-disposition attachment', async () => {
		const now = Math.floor(Date.now() / 1000);
		const key = 'archives/item-1/html';
		await env.DB.prepare(
			'INSERT INTO renders (r2_key, item_id, kind, url, sha256, bytes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
		)
			.bind(key, 'item-1', 'html', 'https://example.test/a', 'a'.repeat(64), 10, now, now)
			.run();
		const res = await call('GET', `/presign?key=${encodeURIComponent(key)}&download=1`, {
			token: TOKENS.potato,
			env: configured(),
		});
		expect(res.res.status, res.text).toBe(200);
		const url = new URL(res.json<{ url: string }>().url);
		expect(url.searchParams.get('response-content-disposition')).toBe('attachment; filename="archive.html"');
		// Downloads are an archive capability only, not a generic presign switch.
		const refused = await call('GET', `/presign?key=${encodeURIComponent('backups/harbor-2026-11-24T03-10-00Z.db.zst')}&download=1`, {
			token: TOKENS.potato,
			env: configured(),
		});
		expect(refused.res.status).toBe(400);
	});

	it('signs an archive key whose item id contains dots', async () => {
		const now = Math.floor(Date.now() / 1000);
		const key = 'archives/a..b/html';
		await env.DB.prepare(
			'INSERT INTO renders (r2_key, item_id, kind, url, sha256, bytes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
		)
			.bind(key, 'a..b', 'html', 'https://example.test/a', 'a'.repeat(64), 10, now, now)
			.run();
		const res = await call('GET', `/presign?key=${encodeURIComponent(key)}`, {
			token: TOKENS.potato,
			env: configured(),
		});
		expect(res.res.status, res.text).toBe(200);
	});

	it('refuses a backup key whose name is not a snapshot', async () => {
		for (const key of ['backups/x', 'backups/harbor.db.zip', 'backups/../etc/passwd', 'backups/']) {
			const res = await call('GET', `/presign?key=${encodeURIComponent(key)}`, {
				token: TOKENS.potato,
				env: configured(),
			});
			expect(res.res.status, key).toBe(400);
		}
	});

	it('refuses traversal and unknown prefixes before touching the bucket', async () => {
		for (const key of ['../secrets', 'incoming/../../x', '/incoming/a/0', 'backups/x', '']) {
			const res = await call('GET', `/presign?key=${encodeURIComponent(key)}`, {
				token: TOKENS.potato,
				env: configured(),
			});
			expect(res.res.status, key).toBe(400);
		}
	});

	it('refuses an archive key no render wrote', async () => {
		const res = await call('GET', `/presign?key=${encodeURIComponent('archives/item-1/html')}`, {
			token: TOKENS.potato,
			env: configured(),
		});
		expect(res.res.status).toBe(404);
	});

	it('signs a rendered archive key, and refuses a malformed one', async () => {
		const now = Math.floor(Date.now() / 1000);
		const key = 'archives/item-1/html';
		await env.DB.prepare(
			'INSERT INTO renders (r2_key, item_id, kind, url, sha256, bytes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
		)
			.bind(key, 'item-1', 'html', 'https://example.test/a', 'a'.repeat(64), 10, now, now)
			.run();
		const res = await call('GET', `/presign?key=${encodeURIComponent(key)}`, {
			token: TOKENS.potato,
			env: configured(),
		});
		expect(res.res.status, res.text).toBe(200);
		const body = res.json<{ url: string; expires_at: number }>();
		const url = new URL(body.url);
		expect(url.host).toBe('abc123account.r2.cloudflarestorage.com');
		expect(url.pathname).toBe('/harbor-intake/archives/item-1/html');
		expect(Number(url.searchParams.get('X-Amz-Expires'))).toBeLessThanOrEqual(300);

		// Only the three fixed artifact names under an item are signable.
		for (const bad of ['archives/item-1/exe', 'archives/../item/html', 'archives/item-1/sub/html']) {
			const refused = await call('GET', `/presign?key=${encodeURIComponent(bad)}`, {
				token: TOKENS.potato,
				env: configured(),
			});
			expect(refused.res.status, bad).toBe(400);
		}
	});

	it('says so when the R2 credential is missing, instead of signing garbage', async () => {
		const id = await seedJob({ kind: 'upload', withBlob: true });
		const res = await call('GET', `/presign?key=incoming/${id}/0`, { token: TOKENS.potato });
		expect(res.res.status).toBe(503);
	});
});
