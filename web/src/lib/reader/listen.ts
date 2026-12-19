// The reader's Listen control: the pure parts of the moving word highlight and
// the clock. The reader page owns the audio element and the overlay; these
// functions only answer "which word is now", "what time is this" and "where on
// the page does this word sit", so they can be tested without a browser's
// layout or audio.

import type { ListenPart, ListenWord } from '#lib/api';

/**
 * The index of the word that is being spoken at ms on the narration's clock,
 * or -1 when there are no words. During a pause between words the previous
 * word stays lit until the next one starts, which reads as the cursor waiting
 * rather than blinking off. After the last word it stays on the last word.
 */
export function wordIndexAt(words: readonly ListenWord[], ms: number): number {
	if (words.length === 0) return -1;
	if (ms <= words[0]![2]) return 0;
	let low = 0;
	let high = words.length - 1;
	while (low < high) {
		const mid = Math.ceil((low + high) / 2);
		if (words[mid]![2] <= ms) low = mid;
		else high = mid - 1;
	}
	return low;
}

/** The audio time at which a part starts, from the lengths of the parts before it. */
export function partStartMs(parts: readonly ListenPart[], index: number): number {
	let total = 0;
	for (let i = 0; i < index && i < parts.length; i++) total += parts[i]!.duration_ms;
	return total;
}

/** The narration's whole length from its parts (or duration_ms when there are none). */
export function totalDurationMs(parts: readonly ListenPart[], fallback = 0): number {
	if (parts.length === 0) return fallback;
	return parts.reduce((sum, part) => sum + part.duration_ms, 0);
}

/** m:ss, the way a player shows audio time. Negative or NaN becomes 0:00. */
export function formatClock(ms: number): string {
	if (!Number.isFinite(ms) || ms < 0) ms = 0;
	const whole = Math.floor(ms / 1000);
	const minutes = Math.floor(whole / 60);
	const seconds = whole % 60;
	return `${minutes}:${String(seconds).padStart(2, '0')}`;
}

/** One rectangle of the word overlay, relative to the wrapper that hosts it. */
export type WordBox = { left: number; top: number; width: number; height: number };

/**
 * The rectangles for a word's DOM range, positioned inside wrapper. A word
 * that wraps onto a second line has two, and each one gets its own box; the
 * boxes are an absolutely positioned overlay, so the reader's DOM is never
 * edited. Ranges without layout (jsdom, display:none) produce no boxes.
 */
export function boxesForRange(range: Range, wrapper: Element): WordBox[] {
	const wrap = wrapper.getBoundingClientRect();
	const rects: ArrayLike<DOMRect> | DOMRect[] =
		typeof range.getClientRects === 'function' ? range.getClientRects() : [range.getBoundingClientRect()];
	const list = Array.from(rects as ArrayLike<DOMRect>);
	const out: WordBox[] = [];
	for (const rect of list) {
		if (!rect || rect.width <= 0 || rect.height <= 0) continue;
		out.push({
			left: rect.left - wrap.left,
			top: rect.top - wrap.top,
			width: rect.width,
			height: rect.height
		});
	}
	return out;
}

/** The narration clock for the current part: earlier parts plus this part's time. */
export function elapsedForPart(parts: readonly ListenPart[], index: number, partTimeMs: number): number {
	return partStartMs(parts, index) + Math.max(0, partTimeMs);
}
