import { AwsClient } from 'aws4fetch';
import { validName } from './backups';
import { PRESIGN_TTL_SECONDS } from './constants';
import type { Env } from './types';

// A short-lived, S3-style GET for one known key. The browser fetches the bytes
// straight from R2: they never pass through the Worker (a Worker-served signed
// URL would be a public read path, design.md §11) and the potato needs no R2
// credentials for ordinary reads.
//
// The credential is a read-only R2 API token, held as a Worker secret, scoped to
// this bucket. It is not in D1 and never leaves the Worker.

export interface PresignResult {
	url: string;
	expires_at: number;
}

export function presignConfigured(env: Env): boolean {
	return Boolean(env.R2_ACCOUNT_ID && env.R2_ACCESS_KEY_ID && env.R2_SECRET_ACCESS_KEY);
}

/**
 * A key is either a job blob, which D1 has to prove, an archive artifact, which
 * the `renders` row proves (one fixed key per item and kind), or a backup, which
 * its own name proves: the bucket holds snapshots the database never saw and
 * must not need a row to be restorable (issue #60).
 */
export type KeyScope = 'job' | 'backup' | 'archive';

/** Only the prefixes this Worker writes, and only keys that look like them. */
export function presignKeyScope(key: string): KeyScope | null {
	if (!key || key.length > 512) return null;
	if (key.startsWith('/') || key.includes('\\')) return null;
	// Reject traversal segments, not any key containing dots: a contract-valid
	// item id like `a..b` lives inside one segment and is safe.
	if (key.split('/').some((segment) => segment === '' || segment === '.' || segment === '..')) return null;
	if (key.startsWith('backups/')) {
		return validName(key.slice('backups/'.length)) ? 'backup' : null;
	}
	if (key.startsWith('archives/')) {
		return /^archives\/[A-Za-z0-9][A-Za-z0-9._-]*\/(html|screenshot|pdf)$/.test(key) ? 'archive' : null;
	}
	return /^(incoming|media)\/[A-Za-z0-9._\-/]+$/.test(key) ? 'job' : null;
}

/**
 * The bucket a key belongs to. Snapshots live in their own bucket (the BACKUPS
 * binding), so a backup signed against the intake bucket would answer 404 and
 * look like a missing snapshot.
 */
export function bucketFor(env: Env, scope: KeyScope): string {
	if (scope === 'backup') return env.R2_BACKUPS_BUCKET ?? 'harbor-backups';
	return env.R2_BUCKET;
}

export async function presign(env: Env, key: string, bucket: string, now: number, download = false): Promise<PresignResult> {
	if (!presignConfigured(env)) throw new Error('presign is not configured');
	const client = new AwsClient({
		accessKeyId: env.R2_ACCESS_KEY_ID as string,
		secretAccessKey: env.R2_SECRET_ACCESS_KEY as string,
		service: 's3',
		region: 'auto',
	});

	const encoded = key.split('/').map(encodeURIComponent).join('/');
	const url = new URL(`https://${env.R2_ACCOUNT_ID}.r2.cloudflarestorage.com/${bucket}/${encoded}`);
	url.searchParams.set('X-Amz-Expires', String(PRESIGN_TTL_SECONDS));
	if (download) {
		// Only archives are ever downloadable: an archived HTML document must
		// not open as a page from R2; the app's viewer sandboxes it instead.
		const kind = key.split('/').pop() ?? '';
		const names: Record<string, string> = { html: 'archive.html', screenshot: 'screenshot.jpg', pdf: 'archive.pdf' };
		url.searchParams.set('response-content-disposition', `attachment; filename="${names[kind] ?? 'archive'}"`);
	}

	// aws4fetch signs the query rather than the headers, which is what makes the
	// URL itself the capability.
	const signed = await client.sign(url.toString(), { method: 'GET', aws: { signQuery: true } });
	return { url: signed.url.toString(), expires_at: now + PRESIGN_TTL_SECONDS };
}
