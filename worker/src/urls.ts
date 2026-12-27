// URL guard for the Worker's outbound fetches (design.md §4, plans/11).
// The render route and archive inliner fetch arbitrary public URLs on behalf of
// the potato; neither gets to be a confused deputy for loopback or private
// addresses.

function isPrivateIPv4(a: number, b: number, c: number, d: number): boolean {
	if ([a, b, c, d].some((x) => !Number.isInteger(x) || x < 0 || x > 255)) return true;
	if (a === 0 || a === 10 || a === 127) return true;
	if (a === 100 && b >= 64 && b <= 127) return true;
	if (a === 169 && b === 254) return true;
	if (a === 172 && b >= 16 && b <= 31) return true;
	if (a === 192 && b === 168) return true;
	return a >= 224;
}

function ipv6Hextets(host: string): number[] | null {
	const parts = host.toLowerCase().split('::');
	if (parts.length > 2) return null;
	const left = parts[0] ? parts[0].split(':') : [];
	const right = parts.length === 2 && parts[1] ? parts[1].split(':') : [];
	const parse = (chunk: string) => (/^[0-9a-f]{1,4}$/.test(chunk) ? parseInt(chunk, 16) : NaN);
	const leftNums = left.map(parse);
	const rightNums = right.map(parse);
	if ([...leftNums, ...rightNums].some((n) => !Number.isInteger(n))) return null;
	if (parts.length === 2) {
		const missing = 8 - (leftNums.length + rightNums.length);
		if (missing < 1) return null;
		return [...leftNums, ...Array<number>(missing).fill(0), ...rightNums];
	}
	return leftNums.length === 8 ? leftNums : null;
}

function isPrivateIPv6(host: string): boolean {
	const hextets = ipv6Hextets(host);
	if (!hextets) return true;
	const first = hextets[0]!;
	// ::/128 unspecified and ::1 loopback
	if (hextets.slice(0, 7).every((v) => v === 0) && (hextets[7] === 0 || hextets[7] === 1)) return true;
	// IPv4-mapped (::ffff:a.b.c.d) and IPv4-compatible (::a.b.c.d)
	if (hextets.slice(0, 5).every((v) => v === 0) && (hextets[5] === 0xffff || hextets[5] === 0)) {
		const hi = hextets[6]!;
		const lo = hextets[7]!;
		return isPrivateIPv4(hi >> 8, hi & 0xff, lo >> 8, lo & 0xff);
	}
	// fc00::/7 unique local, fe80::/10 link local, fec0::/10 site local, ff00::/8 multicast
	if ((first & 0xfe00) === 0xfc00) return true;
	if ((first & 0xffc0) === 0xfe80) return true;
	if ((first & 0xffc0) === 0xfec0) return true;
	if ((first & 0xff00) === 0xff00) return true;
	// ::/96 (deprecated IPv4-compatible) other than the above is not public
	if (hextets.slice(0, 6).every((v) => v === 0)) return true;
	return false;
}

/**
 * A page URL the render Worker may open: http(s) with a host, no credentials,
 * and no loopback/private address (IPv4 or IPv6). The potato token is the only
 * caller, but a render is an outbound fetch and does not get to be a confused
 * deputy.
 */
export function isRenderableURL(raw: string): boolean {
	let u: URL;
	try {
		u = new URL(raw);
	} catch {
		return false;
	}
	if (u.protocol !== 'http:' && u.protocol !== 'https:') return false;
	if (!u.hostname || u.username || u.password) return false;
	const host = u.hostname.toLowerCase().replace(/\.$/, '');
	if (host.startsWith('[') && host.endsWith(']')) {
		return !isPrivateIPv6(host.slice(1, -1));
	}
	if (host === 'localhost' || host.endsWith('.localhost') || host.endsWith('.local') || host.endsWith('.internal')) return false;
	const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
	if (v4) return !isPrivateIPv4(Number(v4[1]), Number(v4[2]), Number(v4[3]), Number(v4[4]));
	return true;
}

