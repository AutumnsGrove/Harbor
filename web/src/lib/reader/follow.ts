// Keeping the word being read near the middle of the screen. The host owns the scroll; the shared
// read-along client only paints the word, so the follow rule lives beside the reader page, as Glimmer's
// own reader does for its moving line.

/** What the follow rule needs from a word: its viewport rect's top and height. */
export type WordRect = { top: number; height: number };

/** The comfortable band a word may sit in without the page moving under the reader. */
const BAND_TOP = 0.38;
const BAND_BOTTOM = 0.62;

/**
 * The scroll offset that brings a word to the middle of the viewport, or null when it is already in the
 * comfortable band or cannot be measured. `instant` is for a word screens away (the start, a seek): a
 * smooth scroll across a long article is a blur, not a move.
 */
export function followScroll(
	rect: WordRect,
	viewportHeight: number
): { top: number; instant: boolean } | null {
	if (!Number.isFinite(viewportHeight) || viewportHeight <= 0) return null;
	if (!Number.isFinite(rect.top) || !Number.isFinite(rect.height) || rect.height <= 0) return null;
	const bottom = rect.top + rect.height;
	if (rect.top > viewportHeight * BAND_TOP && bottom < viewportHeight * BAND_BOTTOM) return null;
	const by = rect.top + rect.height / 2 - viewportHeight * 0.5;
	return { top: by, instant: Math.abs(by) > viewportHeight * 2 };
}
