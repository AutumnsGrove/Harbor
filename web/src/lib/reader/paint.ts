// Painting highlights over the reader's DOM. The server resolved the spans
// against its normalised text; this wraps each one in a <mark> that carries the
// highlight's id and colour so the page can style it and the owner can click it.
// Wrapping is the only DOM change, so the text, and therefore every offset,
// stays what it was.

import { domRangeForSpan } from './text';
import { colorName } from './colors';

export type PaintableHighlight = {
	id: string;
	color: string;
	start: number;
	end: number;
};

/**
 * Wraps each highlight's span in the reader with a `<mark class="hl hl-<color>">`.
 * Returns how many were painted.
 *
 * Spans are painted in text order and one that overlaps an already-painted
 * span is left unpainted (it is still listed and editable): nesting one mark
 * inside another would move the click target and make the colour ambiguous.
 * Marks without a highlight are unwrapped first, so calling this twice with
 * the same list is the same as calling it once.
 */
export function paintHighlights(root: HTMLElement, text: string, highlights: readonly PaintableHighlight[]): number {
	unwrap(root);
	const ordered = [...highlights]
		.filter((hl) => Number.isInteger(hl.start) && Number.isInteger(hl.end) && hl.end > hl.start)
		.sort((a, b) => a.start - b.start || b.end - a.end);
	const painted: Array<[number, number]> = [];
	let count = 0;
	for (const hl of ordered) {
		if (painted.some(([start, end]) => hl.start < end && start < hl.end)) continue;
		const range = domRangeForSpan(root, text, hl.start, hl.end);
		if (!range) continue;
		const mark = document.createElement('mark');
		mark.className = `hl hl-${hl.color}`;
		mark.dataset.highlightId = hl.id;
		mark.setAttribute('tabindex', '0');
		mark.setAttribute('role', 'button');
		const fragment = range.extractContents();
		mark.appendChild(fragment);
		mark.setAttribute('aria-label', `${colorName(hl.color)} highlight: ${mark.textContent ?? ''}`);
		range.insertNode(mark);
		painted.push([hl.start, hl.end]);
		count++;
	}
	return count;
}

/** Removes every painted mark, keeping its text exactly where it was. */
export function unwrap(root: ParentNode): void {
	for (const mark of Array.from(root.querySelectorAll('mark.hl[data-highlight-id]'))) {
		const parent = mark.parentNode;
		if (!parent) continue;
		while (mark.firstChild) parent.insertBefore(mark.firstChild, mark);
		parent.removeChild(mark);
		parent.normalize?.();
	}
}
