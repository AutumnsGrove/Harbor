/**
 * The home grid's column count is a person's choice, stored in two values:
 * phones and tablets/desktops never have the same room, so changing one must not
 * rewrite the other. The phone setting is capped at two because a phone cannot
 * fit more; the wide setting goes up to six.
 *
 * This lives in localStorage rather than on the server: it is a per-device view
 * preference, not library data, and the API has no preferences table.
 */

export type ColumnKind = 'mobile' | 'wide';

export type ColumnPrefs = Record<ColumnKind, number>;

export const MAX_COLUMNS = 6;
export const MAX_MOBILE_COLUMNS = 2;
export const COLUMN_OPTIONS = [1, 2, 3, 4, 5, 6] as const;
export const DEFAULT_COLUMNS: ColumnPrefs = { mobile: 2, wide: 4 };

/** Must match the mobile container query in app.css. */
export const PHONE_BREAKPOINT = 720;

export const COLUMNS_KEY = 'harbor.columns';
export const COLUMNS_EVENT = 'harbor:columns';

type ColumnStorage = Pick<Storage, 'getItem' | 'setItem'>;

function storageOrNull(): ColumnStorage | null {
	try {
		return typeof localStorage === 'undefined' ? null : localStorage;
	} catch {
		// A browser with storage blocked (private mode, a strict policy) still gets
		// the defaults rather than a broken settings page.
		return null;
	}
}

function allowed(value: unknown, max: number, fallback: number): number {
	const n = typeof value === 'number' ? value : Number(value);
	if (!Number.isInteger(n) || n < 1) return fallback;
	return Math.min(n, max);
}

/** Turns a stored or hand-edited object into two usable counts. */
export function normalizeColumns(raw: unknown): ColumnPrefs {
	const record = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {};
	return {
		mobile: allowed(record.mobile, MAX_MOBILE_COLUMNS, DEFAULT_COLUMNS.mobile),
		wide: allowed(record.wide, MAX_COLUMNS, DEFAULT_COLUMNS.wide)
	};
}

export function readColumns(storage: ColumnStorage | null = storageOrNull()): ColumnPrefs {
	if (!storage) return { ...DEFAULT_COLUMNS };
	try {
		const raw = storage.getItem(COLUMNS_KEY);
		if (!raw) return { ...DEFAULT_COLUMNS };
		return normalizeColumns(JSON.parse(raw) as unknown);
	} catch {
		return { ...DEFAULT_COLUMNS };
	}
}

export function writeColumns(
	prefs: unknown,
	storage: ColumnStorage | null = storageOrNull()
): ColumnPrefs {
	const next = normalizeColumns(prefs);
	try {
		storage?.setItem(COLUMNS_KEY, JSON.stringify(next));
	} catch {
		// Quota or a blocked store: the in-memory toggle still reflects the choice
		// for this session, and the next load falls back to defaults.
	}
	return next;
}

/** Saves one device class and tells the shell (and any open Settings page). */
export function saveColumnChoice(kind: ColumnKind, value: number): ColumnPrefs {
	const next = writeColumns({ ...readColumns(), [kind]: value });
	if (typeof window !== 'undefined') {
		window.dispatchEvent(new Event(COLUMNS_EVENT));
	}
	return next;
}

/** Matches the @container app (max-width: 720px) query in app.css. */
export function isPhoneWidth(width: number): boolean {
	return width <= PHONE_BREAKPOINT;
}
