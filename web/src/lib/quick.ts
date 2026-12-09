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

	const inside = LINK_IN_TEXT.exec(text);
	if (inside) {
		return inside[0] === text ? { url: text } : { url: inside[0], note: text };
	}
	if (BARE_HOST.test(text)) return { url: `https://${text}` };
	return { note: text };
}
