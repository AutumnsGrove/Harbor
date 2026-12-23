// The four highlight colours by name. Used wherever the colour must be more
// than a hue: the painted mark's accessible name, the list rows' hidden label,
// and the styling that gives each colour its own underline shape.

import type { HighlightColor } from '#lib/api';

const NAMES: Record<HighlightColor, string> = {
	amber: 'Amber',
	magenta: 'Magenta',
	teal: 'Teal',
	blue: 'Blue'
};

/** A highlight's colour as a word, falling back to whatever the row holds. */
export function colorName(color: string): string {
	return NAMES[color as HighlightColor] ?? (color ? color[0]!.toUpperCase() + color.slice(1) : '');
}
