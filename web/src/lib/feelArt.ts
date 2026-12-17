// The eight painted covers (plans/15-something-to-look-at.md): a colour field
// and two or three big soft shapes each, no illustration, no bitmap, no font,
// no request. This is the app's port of the mockup's `feelArt` in
// design/mockup/js/covers.js, so the two draw the same cover for the same key
// and seed. The seed (FNV-1a of the item id) nudges one position and one radius
// so two cards of the same feel are cousins, not twins.
import type { FeelKey } from './feel';

function rng(seed: number): () => number {
	let s = seed >>> 0;
	return () => {
		s = (s * 1664525 + 1013904223) >>> 0;
		return s / 4294967296;
	};
}

const W = 240;
const H = 150;

type Stop = [number, string, number?];

function lin(stops: Stop[], uid: string): string {
	const body = stops
		.map(([o, c, a]) => `<stop offset="${o}" stop-color="${c}"${a != null ? ` stop-opacity="${a}"` : ''}/>`)
		.join('');
	return (
		`<defs><linearGradient id="${uid}" x1="0" y1="0" x2="0" y2="1">${body}</linearGradient></defs>` +
		`<rect width="${W}" height="${H}" fill="url(#${uid})"/>`
	);
}

function rad(stops: Stop[], id: string): string {
	const body = stops
		.map(([o, c, a]) => `<stop offset="${o}" stop-color="${c}"${a != null ? ` stop-opacity="${a}"` : ''}/>`)
		.join('');
	return `<radialGradient id="${id}" cx=".5" cy=".5" r=".5">${body}</radialGradient>`;
}

/**
 * The inner SVG markup for one feel. `uid` must be unique in the document (the
 * component derives it from $props.id()), because gradients and filters are
 * referenced by id.
 */
export function feelInner(k: FeelKey, seed: number, uid: string): string {
	const r = rng(seed);
	const g = uid;
	const blur = `<filter id="${g}b" x="-30%" y="-30%" width="160%" height="160%"><feGaussianBlur stdDeviation="${Math.round((H * 0.06 * 1000) / 1000)}"/></filter>`;

	if (k === 'ember') {
		const cy = H * (0.86 + 0.06 * r());
		const rx = W * (0.52 + 0.1 * r());
		return (
			blur +
			lin(
				[
					[0, '#1b0b07'],
					[1, '#391309']
				],
				g
			) +
			`<defs>${rad(
				[
					[0, '#ff9a4d', 0.55],
					[0.55, '#c1502a', 0.18],
					[1, '#c1502a', 0]
				],
				`${g}g`
			)}</defs>` +
			`<ellipse cx="${W * (0.46 + 0.1 * r())}" cy="${cy}" rx="${rx}" ry="${H * (0.44 + 0.08 * r())}" fill="url(#${g}g)"/>` +
			`<ellipse cx="${W * 0.5}" cy="${cy}" rx="${rx * 1.15}" ry="${H * (0.44 + 0.08 * r())}" fill="url(#${g}g)" filter="url(#${g}b)" opacity=".5"/>` +
			`<path d="M0 ${H * 0.82} H${W}" stroke="#f2b866" stroke-opacity=".16" stroke-width="1"/>`
		);
	}
	if (k === 'tide') {
		const y = H * (0.6 + r() * 0.06);
		const amp = H * (0.05 + r() * 0.03);
		const swell = `M0 ${y} C ${W * 0.28} ${y - amp} ${W * 0.44} ${y + amp * 0.8} ${W * 0.66} ${y - amp * 0.5} S ${W * 0.92} ${y + amp * 0.5} ${W} ${y - amp * 0.3}`;
		return (
			lin(
				[
					[0, '#082529'],
					[1, '#0f4047']
				],
				g
			) +
			`<path d="${swell} V${H} H0Z" fill="#1d6b76" opacity=".9"/>` +
			`<path d="${swell}" fill="none" stroke="#a3eee0" stroke-opacity=".45" stroke-width="1.3"/>` +
			`<circle cx="${W * (0.72 + 0.14 * r())}" cy="${H * (0.24 + 0.05 * r())}" r="${H * 0.045}" fill="#dff5ef" opacity=".55"/>`
		);
	}
	if (k === 'moss') {
		const cx = W * (0.3 + 0.3 * r());
		const cy = H * (0.34 + 0.2 * r());
		const rr = Math.max(W, H) * 0.42;
		return (
			blur +
			`<defs>${rad(
				[
					[0, '#26492e'],
					[0.6, '#17301f'],
					[1, '#0c1b12']
				],
				`${g}g`
			)}</defs><rect width="${W}" height="${H}" fill="url(#${g}g)"/>` +
			`<circle cx="${cx}" cy="${cy}" r="${rr}" fill="#3f7048" opacity=".3" filter="url(#${g}b)"/>` +
			`<path d="M0 ${H * (0.8 + r() * 0.06)} Q ${W * 0.5} ${H * (0.66 + r() * 0.08)} ${W} ${H * (0.8 + r() * 0.04)}" fill="none" stroke="#7fb27d" stroke-opacity=".22" stroke-width="1.2"/>`
		);
	}
	if (k === 'dusk') {
		const sx = W * (0.58 + 0.14 * r());
		return (
			lin(
				[
					[0, '#191130'],
					[0.56, '#43214e'],
					[1, '#8f3e5c']
				],
				g
			) +
			`<circle cx="${sx}" cy="${H * 0.56}" r="${H * (0.17 + 0.04 * r())}" fill="#ffd9a0" opacity=".95"/>` +
			`<path d="M0 ${H * 0.72} C ${W * 0.25} ${H * 0.66} ${W * 0.44} ${H * 0.76} ${W * 0.68} ${H * 0.69} S ${W * 0.9} ${H * 0.74} ${W} ${H * 0.7} V${H} H0Z" fill="#180f26"/>`
		);
	}
	if (k === 'paper') {
		const bw = W * (0.36 + 0.1 * r());
		return (
			lin(
				[
					[0, '#eee8d9'],
					[1, '#d9d1bd']
				],
				g
			) +
			`<rect x="${W * 0.13}" y="${H * 0.2}" width="${bw}" height="${H * 0.045}" rx="3" fill="#2a2925"/>` +
			`<rect x="${W * 0.13}" y="${H * 0.3}" width="${W * (0.22 + 0.05 * r())}" height="${H * 0.016}" rx="2" fill="#8b8574" opacity=".8"/>` +
			`<rect x="${W * 0.13}" y="${H * 0.66}" width="${W * 0.2}" height="${H * 0.14}" rx="4" fill="#c9a468" opacity="${(0.5 + 0.25 * r()).toFixed(2)}"/>`
		);
	}
	if (k === 'lamp') {
		const lx = W * (0.32 + 0.14 * r());
		const ly = H * (0.32 + 0.06 * r());
		const lr = H * (0.055 + 0.01 * r());
		return (
			lin(
				[
					[0, '#061110'],
					[1, '#0b2424']
				],
				g
			) +
			`<defs>${rad(
				[
					[0, '#ffe3ae', 0.65],
					[0.4, '#f2b866', 0.22],
					[1, '#f2b866', 0]
				],
				`${g}h`
			)}</defs>` +
			`<circle cx="${lx}" cy="${ly}" r="${lr * 4.2}" fill="url(#${g}h)"/>` +
			`<circle cx="${lx}" cy="${ly}" r="${lr}" fill="#fff0cf"/>` +
			`<path d="M${lx - lr * 1.4} ${H * 0.72} H${lx + lr * 1.4}" stroke="#f2b866" stroke-opacity=".35" stroke-width="2" stroke-linecap="round"/>` +
			`<path d="M${lx - lr * 0.9} ${H * 0.79} H${lx + lr * 0.9}" stroke="#f2b866" stroke-opacity=".2" stroke-width="2" stroke-linecap="round"/>`
		);
	}
	if (k === 'storm') {
		const bx = W * (0.16 + 0.1 * r());
		return (
			blur +
			lin(
				[
					[0, '#121a28'],
					[1, '#28374d']
				],
				g
			) +
			`<path d="M${bx} 0 H${bx + W * 0.3} L${bx + W * 0.06} ${H} H${bx - W * 0.2} Z" fill="#c8d8e8" opacity=".08" filter="url(#${g}b)"/>` +
			`<path d="M${bx + W * 0.14} 0 H${bx + W * 0.22} L${bx + W * 0.02} ${H} H${bx - W * 0.06} Z" fill="#dce8f4" opacity=".07"/>` +
			`<path d="M0 ${H * 0.86} H${W}" stroke="#8fa6bf" stroke-opacity=".18" stroke-width="1"/>`
		);
	}
	// clay
	const cx = W * (0.42 + 0.16 * r());
	const big = H * (0.5 + 0.08 * r());
	const small = big * 0.52;
	return (
		lin(
			[
				[0, '#2c1410'],
				[1, '#53281a']
			],
			g
		) +
		`<circle cx="${cx}" cy="${H * 1.02}" r="${big}" fill="#a04a28" opacity=".9"/>` +
		`<circle cx="${cx}" cy="${H * 1.02}" r="${small}" fill="#d18d54" opacity=".85"/>` +
		`<circle cx="${cx - big * 0.98}" cy="${H * 0.98}" r="${big * 0.3}" fill="#7c3a20" opacity=".7"/>`
	);
}
