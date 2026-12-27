import { describe, expect, it } from 'vitest';
import { call, env, seedTokens, TOKENS } from './helpers';
import type { Env } from '../src/types';

// Phase 9: the potato holds no R2 credential, so a purge asks the Worker. Only
// the three intake prefixes are deletable; backups and paths outside them are
// refused before anything is removed.

describe('object deletion', () => {
	it('deletes an intake key for the potato token', async () => {
		await seedTokens();
		const bucket = (env as unknown as Env).BUCKET;
		await bucket.put('media/ab/abcdef', 'bytes');
		const { res, json } = await call('DELETE', '/objects', {
			token: TOKENS.potato,
			body: JSON.stringify({ keys: ['media/ab/abcdef'] }),
		});
		expect(res.status).toBe(200);
		expect(json<{ deleted: number }>()).toEqual({ deleted: 1 });
		expect(await bucket.get('media/ab/abcdef')).toBeNull();
	});

	it('deletes an archive key and its renders proof', async () => {
		await seedTokens();
		const bucket = (env as unknown as Env).BUCKET;
		const key = 'archives/item-1/html';
		await bucket.put(key, 'archive bytes');
		const now = Math.floor(Date.now() / 1000);
		await (env as unknown as Env).DB.prepare(
			'INSERT INTO renders (r2_key, item_id, kind, url, sha256, bytes, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
		)
			.bind(key, 'item-1', 'html', 'https://example.test/a', 'a'.repeat(64), 13, now, now)
			.run();
		const { res, json } = await call('DELETE', '/objects', {
			token: TOKENS.potato,
			body: JSON.stringify({ keys: [key] }),
		});
		expect(res.status, JSON.stringify(json())).toBe(200);
		expect(await bucket.get(key)).toBeNull();
		const row = await (env as unknown as Env).DB.prepare('SELECT 1 AS ok FROM renders WHERE r2_key = ?')
			.bind(key)
			.first();
		expect(row).toBeNull();
	});

	it('refuses a door token and a missing token', async () => {
		await seedTokens();
		const door = await call('DELETE', '/objects', {
			token: TOKENS.shortcut,
			body: JSON.stringify({ keys: ['incoming/a/1'] }),
		});
		expect(door.res.status).toBe(403);
		const none = await call('DELETE', '/objects', { body: JSON.stringify({ keys: ['incoming/a/1'] }) });
		expect(none.res.status).toBe(401);
	});

	it('refuses a backup key and paths outside the allowlist', async () => {
		await seedTokens();
		for (const key of ['backups/harbor-20261122T180000Z.db.zst', '../etc/passwd', 'other/x', 'incoming/../x']) {
			const { res } = await call('DELETE', '/objects', {
				token: TOKENS.potato,
				body: JSON.stringify({ keys: [key] }),
			});
			expect(res.status, key).toBe(400);
		}
	});

	it('refuses an empty or malformed body', async () => {
		await seedTokens();
		expect((await call('DELETE', '/objects', { token: TOKENS.potato, body: JSON.stringify({ keys: [] }) })).res.status).toBe(400);
		expect((await call('DELETE', '/objects', { token: TOKENS.potato, body: '{"keys": "incoming/a/1"}' })).res.status).toBe(400);
		expect((await call('DELETE', '/objects', { token: TOKENS.potato, body: 'nope' })).res.status).toBe(400);
	});
});
