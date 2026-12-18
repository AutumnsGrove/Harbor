// Dates in the edit form: a <input type="datetime-local"> speaks local time with
// no zone, the API speaks RFC 3339. These two are the whole conversion.

const pad = (n: number) => String(n).padStart(2, '0');

/** An RFC 3339 instant as the local `YYYY-MM-DDTHH:mm` an input holds. */
export function toLocalInput(iso: string): string {
	const d = new Date(iso);
	if (Number.isNaN(d.getTime())) return '';
	return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** What an input holds as an RFC 3339 instant, or `null` when it is not a date. */
export function fromLocalInput(value: string): string | null {
	if (!value) return null;
	const d = new Date(value);
	return Number.isNaN(d.getTime()) ? null : d.toISOString();
}

/** True when two inputs name the same minute: the form only sends what moved. */
export function sameMinute(inputValue: string, iso: string): boolean {
	return inputValue === toLocalInput(iso);
}
