import { sha256Hex } from './auth';
import { MAX_NOTE_CHARS, contentAllowed } from './constants';
import { incomingKey } from './queue';
import { TELEGRAM_FILE_LIMIT_BYTES, download, getFile, reply } from './telegram-api';
import type { Env } from './types';

// Photos, documents and albums. Telegram sends each file of an album as its own
// update, with no "album complete" signal and possibly concurrently (design.md
// §5). So:
//
//   - an album's job id is derived from `<chat_id>:<media_group_id>`, which means
//     every update for the album computes the same id and the same R2 keys with
//     no coordination: whichever insert lands first creates the job, the others
//     just add their blob;
//   - the blob index `n` is the Telegram message_id, caller-supplied, never
//     "count + 1", so two simultaneous updates cannot race for one index;
//   - each update bumps `touched_at`, and the claim query holds a grouped job
//     back until it has been quiet for ALBUM_HOLD_SECONDS.
//
// One known edge: a file arriving after the hold has passed *and* after the
// potato has claimed the job lands on a job that is already being processed.
// The hold is long compared with how fast an album uploads, so this is accepted.

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);

interface Picked {
	fileId: string;
	contentType: string;
	filename: string | null;
	declared: number | null;
}

function pick(message: Obj): Picked | null {
	if (Array.isArray(message.photo)) {
		// Telegram lists the sizes of one photo smallest first; the largest is last.
		const largest = message.photo.filter(isObj).filter((p) => typeof p.file_id === 'string').at(-1);
		if (!largest) return null;
		return {
			fileId: largest.file_id as string,
			contentType: 'image/jpeg',
			filename: null,
			declared: typeof largest.file_size === 'number' ? largest.file_size : null,
		};
	}
	if (isObj(message.document) && typeof message.document.file_id === 'string') {
		const doc = message.document;
		return {
			fileId: doc.file_id as string,
			contentType: typeof doc.mime_type === 'string' ? doc.mime_type.split(';')[0]!.trim() : '',
			filename: typeof doc.file_name === 'string' && doc.file_name ? doc.file_name : null,
			declared: typeof doc.file_size === 'number' ? doc.file_size : null,
		};
	}
	return null;
}

/** A UUID-shaped id that is the same for every update of one album. */
async function albumJobId(groupKey: string): Promise<string> {
	const h = await sha256Hex(`telegram-album:${groupKey}`);
	return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20, 32)}`;
}

export const isMedia = (message: Obj): boolean => Array.isArray(message.photo) || isObj(message.document);

export async function handleMedia(
	env: Env,
	args: { message: Obj; chatId: number; messageId: number; updateId: number; now: number; waitUntil: (p: Promise<unknown>) => void },
): Promise<void> {
	const { message, chatId, messageId, updateId, now, waitUntil } = args;
	const say = (text: string) => waitUntil(reply(env, chatId, text));
	const tooBig = () => say(`that file is over Telegram's 20 MB limit for bots, so it wasn't saved`);

	const picked = pick(message);
	if (!picked) return;
	if (!contentAllowed(picked.contentType)) return say("that file type isn't supported yet");
	if (picked.declared !== null && picked.declared > TELEGRAM_FILE_LIMIT_BYTES) return tooBig();

	// A retry of an update we already stored must not download the file again.
	const seen = await env.DB.prepare('SELECT 1 AS seen FROM telegram_updates WHERE update_id = ?').bind(updateId).first();
	if (seen) return;

	const located = await getFile(env, picked.fileId);
	if (!located) return say("couldn't fetch that file from Telegram, try sending it again");
	if (located.size !== null && located.size > TELEGRAM_FILE_LIMIT_BYTES) return tooBig();
	const file = await download(env, located.path);
	if (!file.ok) {
		return file.reason === 'too-large' ? tooBig() : say("couldn't fetch that file from Telegram, try sending it again");
	}

	const groupId = typeof message.media_group_id === 'string' && message.media_group_id ? message.media_group_id : null;
	const groupKey = groupId ? `${chatId}:${groupId}` : null;
	const jobId = groupKey ? await albumJobId(groupKey) : crypto.randomUUID();
	const key = incomingKey(jobId, messageId);
	const caption = typeof message.caption === 'string' && message.caption.trim() ? message.caption.trim().slice(0, MAX_NOTE_CHARS) : null;
	const payload = JSON.stringify({
		chat_id: chatId,
		message_id: messageId,
		update_id: updateId,
		...(picked.filename ? { filename: picked.filename } : {}),
	});

	// R2 first, D1 second: a claim must never see a job whose blob is not there yet.
	// A failure after this line leaves an orphan object, which the daily sweep takes.
	await env.BUCKET.put(key, file.bytes, {
		httpMetadata: { contentType: picked.contentType },
		customMetadata: { source: 'telegram', job: jobId },
	});

	let created = true;
	try {
		const results = await env.DB.batch([
			env.DB.prepare('INSERT INTO telegram_updates (update_id, received_at) VALUES (?, ?)').bind(updateId, now),
			env.DB.prepare(
				`INSERT OR IGNORE INTO jobs (id, source, kind, note, title, payload_json, group_key, touched_at, created_at, updated_at)
				 VALUES (?, 'telegram', 'upload', ?, ?, ?, ?, ?, ?, ?)`,
			).bind(jobId, caption, picked.filename, payload, groupKey, now, now, now),
			// Every file of an album restarts the hold; a caption on a later file is kept
			// if the first had none. A single file is unaffected by this statement.
			env.DB.prepare(
				`UPDATE jobs SET touched_at = ?, note = COALESCE(note, ?) WHERE id = ? AND status = 'queued' AND group_key IS NOT NULL`,
			).bind(now, caption, jobId),
			env.DB.prepare(
				`INSERT OR IGNORE INTO blobs (job_id, n, r2_key, content_type, bytes, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			).bind(jobId, messageId, key, picked.contentType, file.bytes.byteLength, now),
		]);
		created = (results[1]?.meta.changes ?? 0) > 0;
	} catch (err) {
		const dup = await env.DB.prepare('SELECT 1 AS seen FROM telegram_updates WHERE update_id = ?').bind(updateId).first();
		if (dup) return;
		throw err;
	}
	// One confirmation per job: the file that created the album speaks, the rest are quiet.
	if (created) say('saved');
}
