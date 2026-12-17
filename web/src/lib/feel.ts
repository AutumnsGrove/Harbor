// The eight painted covers a save without a picture wears (plans/15). The keys
// are a closed set: they mirror model.Feels() in Go and the Jev feel criteria.
// A stored pick wins; otherwise the fallback is seeded from the item's id with
// the same FNV-1a hash the ratio and light use, so the card, the item page and
// the mockup agree.
import { seedOf } from './art';

export type FeelKey =
	| 'ember'
	| 'tide'
	| 'moss'
	| 'dusk'
	| 'paper'
	| 'lamp'
	| 'storm'
	| 'clay';

export type Feel = {
	key: FeelKey;
	name: string;
	/** The one-line meaning the model's criteria and the gallery share. */
	why: string;
};

export const FEELS: readonly Feel[] = [
	{ key: 'ember', name: 'Ember', why: 'a warm low glow — cooking, craft, something saved because it glowed' },
	{ key: 'tide', name: 'Tide', why: 'deep teal and one calm swell — systems, technical writing, long reads' },
	{ key: 'moss', name: 'Moss', why: 'an even green field — nature, health, gardens, quiet reference' },
	{
		key: 'dusk',
		name: 'Dusk',
		why: 'violet into rose with one pale sun — film, music, culture, night thoughts'
	},
	{ key: 'paper', name: 'Paper', why: 'pale linen with a printed rule — essays, papers, documentation' },
	{ key: 'lamp', name: 'Lamp', why: 'one lit thing in the dark — philosophy, focus, a single idea' },
	{ key: 'storm', name: 'Storm', why: 'slate and a single pale shaft — news, security, money, hard problems' },
	{ key: 'clay', name: 'Clay', why: 'terracotta discs — making logs, pottery, woodwork, the workshop' }
];

/** The eight keys in a stable order, for the picker and the gallery. */
export const FEEL_LIST: readonly FeelKey[] = FEELS.map((feel) => feel.key);

export function isFeel(value: unknown): value is FeelKey {
	return typeof value === 'string' && (FEEL_LIST as readonly string[]).includes(value);
}

/** The seeded fallback: FNV-1a of the item id, modulo eight. */
export function fallbackFeel(id: string): FeelKey {
	return FEEL_LIST[seedOf(id) % FEEL_LIST.length] ?? 'tide';
}

/**
 * The feel to draw for an item: its stored pick when it is one of the eight,
 * otherwise the fallback. Same pure function on the card, the item page and the
 * pending card.
 */
export function feelFor(item: { id: string; coverFeel?: string | null }): FeelKey {
	return isFeel(item.coverFeel) ? item.coverFeel : fallbackFeel(item.id);
}

export function feelName(key: FeelKey): string {
	return FEELS.find((feel) => feel.key === key)?.name ?? 'Tide';
}
