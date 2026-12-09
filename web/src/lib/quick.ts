// What the quick-save page's one field becomes. A link on its own is a link, a
// link inside a sentence is a link with the sentence as its note, and anything
// else is a note. The server still canonicalises and merges: this only decides
// which field the text goes in.

export type QuickSave = { url?: string; note?: string };

const LINK_IN_TEXT = /https?:\/\/[^\s<>"']+/i;
// A bare host such as `example.com/page`, with no scheme and no spaces.
const BARE_HOST = /^(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}(?:[/?#]\S*)?$/i;

export function classifyQuick(input: string): QuickSave | null {
	const text = input.trim();
	if (!text) return null;

	const found = LINK_IN_TEXT.exec(text);
	const link = found ? trimLink(found[0]) : '';
	if (link) {
		// The whole field is one token (a link, perhaps with a stray "!"): nothing to note.
		return found![0] === text ? { url: link } : { url: link, note: text };
	}
	if (BARE_HOST.test(text)) return { url: `https://${text}` };
	return { note: text };
}

/**
 * Drop what a sentence puts after a link: closing punctuation, and a closing
 * bracket only when the link did not open it. `see (https://x.com/a).` is
 * https://x.com/a, while a Wikipedia address keeps its own parenthesis.
 */
export function trimLink(link: string): string {
	const pairs: Record<string, string> = { ')': '(', ']': '[', '}': '{' };
	let out = link;
	while (out) {
		const last = out[out.length - 1]!;
		const open = pairs[last];
		const count = (ch: string) => out.split(ch).length - 1;
		if (/[.,;:!?'"]/.test(last) || (open !== undefined && count(last) > count(open))) {
			out = out.slice(0, -1);
		} else {
			break;
		}
	}
	return out;
}
