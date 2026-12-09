import { constantTimeEqual, sha256Hex } from './auth';
import { MAX_LINK_CHARS, MAX_NOTE_CHARS, MAX_SAVE_BODY_BYTES } from './constants';
import { handleMedia, isMedia } from './telegram-media';
import { reply } from './telegram-api';
import type { Env } from './types';

// The Telegram door. design.md §4 and docs/plans/04-doors.md are the source for
// the order of the checks below, and the order is the security model:
//
//   1. the secret header, against the `telegram` token row  -> 401, no write
//   2. the sender against TELEGRAM_OWNER_ID                  -> bare 200, no write
//   3. only then: the update id, the job, the reply
//
// A bot username is public, so a stranger can reach step 1 with a valid secret
// only if the secret leaked; step 2 is what keeps them from costing a D1 write
// or learning that the bot exists (no reply). Everything that is not a message
// we handle answers 200, because Telegram retries any other status.

const SECRET_HEADER = 'x-telegram-bot-api-secret-token';
const URL_PATTERN = /https?:\/\/[^\s<>"']+/i;

const ok = () => new Response('{"ok":true}', { headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' } });
const fail = (status: number, error: string) =>
	new Response(JSON.stringify({ error }), {
		status,
		headers: { 'content-type': 'application/json; charset=utf-8', 'cache-control': 'no-store' },
	});

type Obj = Record<string, unknown>;
const isObj = (v: unknown): v is Obj => typeof v === 'object' && v !== null && !Array.isArray(v);
const isId = (v: unknown): v is number => typeof v === 'number' && Number.isSafeInteger(v);

/** Is the secret header the one the `telegram` row holds? No write, not even last-seen. */
async function secretValid(env: Env, req: Request): Promise<boolean> {
	const presented = req.headers.get(SECRET_HEADER);
	if (!presented) return false;
	const hash = await sha256Hex(presented);
	const row = await env.DB.prepare("SELECT sha256 FROM tokens WHERE id = 'telegram' AND revoked_at IS NULL")
		.first<{ sha256: string }>();
	return row !== null && constantTimeEqual(hash, row.sha256);
}

/** Drop what a sentence puts after a link; a closing bracket only if the link did not open it. */
export function trimLink(link: string): string {
	const pairs: Record<string, string> = { ')': '(', ']': '[', '}': '{' };
	let out = link;
	while (out) {
		const last = out[out.length - 1]!;
		const open = pairs[last];
		const count = (ch: string) => out.split(ch).length - 1;
		if (/[.,;:!?'"]/.test(last) || (open !== undefined && count(last) > count(open))) out = out.slice(0, -1);
		else break;
	}
	return out;
}

export interface TelegramSave {
	kind: 'link' | 'note';
	link: string | null;
	note: string | null;
}

/**
 * Text with a URL is a link with the text as its note; text without one is a
 * note. The note is dropped when it is just the URL, so a bare paste stays bare.
 */
export function classify(text: string): TelegramSave | null {
	const trimmed = text.trim();
	if (!trimmed) return null;
	const match = URL_PATTERN.exec(trimmed);
	const link = match ? trimLink(match[0]) : '';
	if (link && link.length <= MAX_LINK_CHARS) {
		return { kind: 'link', link, note: match![0] === trimmed ? null : trimmed.slice(0, MAX_NOTE_CHARS) };
	}
	return { kind: 'note', link: null, note: trimmed.slice(0, MAX_NOTE_CHARS) };
}

async function readBody(req: Request): Promise<{ text: string } | { response: Response }> {
	const declared = Number(req.headers.get('content-length') ?? 0);
	if (declared > MAX_SAVE_BODY_BYTES) return { response: fail(413, 'body too large') };
	const text = await req.text();
	if (text.length > MAX_SAVE_BODY_BYTES) return { response: fail(413, 'body too large') };
	return { text };
}

export async function handleWebhook(
	env: Env,
	req: Request,
	now: number,
	waitUntil: (p: Promise<unknown>) => void,
): Promise<Response> {
	if (!(await secretValid(env, req))) return fail(401, 'unauthorized');

	const body = await readBody(req);
	if ('response' in body) return body.response;
	let update: unknown;
	try {
		update = JSON.parse(body.text);
	} catch {
		return fail(400, 'not json');
	}

	if (!isObj(update) || !isId(update.update_id) || !isObj(update.message)) return ok();
	const message = update.message;
	const from = isObj(message.from) ? message.from : null;
	const chat = isObj(message.chat) ? message.chat : null;
	if (!from || !chat || !isId(chat.id) || !isId(message.message_id)) return ok();

	// Fail closed: an unset owner means the bot answers nobody.
	const owner = Number(env.TELEGRAM_OWNER_ID ?? Number.NaN);
	if (!Number.isSafeInteger(owner) || from.id !== owner) return ok();

	const updateId = update.update_id;

	// Last seen is how Settings notices a door that silently broke. Written only
	// once the sender is confirmed, so strangers never cause it.
	waitUntil(
		env.DB.prepare("UPDATE tokens SET last_seen_at = ? WHERE id = 'telegram'")
			.bind(now)
			.run()
			.catch(() => undefined),
	);

	if (isMedia(message)) {
		await handleMedia(env, { message, chatId: chat.id, messageId: message.message_id, updateId, now, waitUntil });
		return ok();
	}

	if (typeof message.text !== 'string') return ok();
	const save = classify(message.text);
	if (!save) return ok();

	const jobId = crypto.randomUUID();
	const payload = JSON.stringify({ chat_id: chat.id, message_id: message.message_id, update_id: updateId });
	try {
		// One transaction: the update id is only remembered if the job landed, so a
		// failure here is retried by Telegram instead of being mistaken for a duplicate.
		await env.DB.batch([
			env.DB.prepare('INSERT INTO telegram_updates (update_id, received_at) VALUES (?, ?)').bind(updateId, now),
			env.DB.prepare(
				`INSERT INTO jobs (id, source, kind, link, note, payload_json, touched_at, created_at, updated_at)
				 VALUES (?, 'telegram', ?, ?, ?, ?, ?, ?, ?)`,
			).bind(jobId, save.kind, save.link, save.note, payload, now, now, now),
		]);
	} catch (err) {
		const seen = await env.DB.prepare('SELECT 1 AS seen FROM telegram_updates WHERE update_id = ?')
			.bind(updateId)
			.first<{ seen: number }>();
		if (seen) return ok();
		throw err;
	}

	waitUntil(reply(env, chat.id, 'saved'));
	return ok();
}
