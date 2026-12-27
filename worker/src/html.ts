// Shared HTML tag scanning: one attribute-state machine so the sanitiser and
// the archive inliner agree where a tag ends (quoted `>` does not close it).

/** Find the closing `>` of a tag using HTML attribute-state rules. */
export function findTagEnd(html: string, start: number): number {
	type State =
		| 'tagName'
		| 'beforeAttr'
		| 'attrName'
		| 'afterAttrName'
		| 'beforeValue'
		| 'unquoted'
		| 'double'
		| 'single'
		| 'afterQuoted'
		| 'selfClosing';
	let state: State = 'tagName';
	let i = start;
	if (html[i] === '/') i++;
	while (i < html.length) {
		const ch = html[i]!;
		const ws = /\s/.test(ch);
		switch (state) {
			case 'tagName':
				if (ch === '>') return i;
				if (ws) state = 'beforeAttr';
				else if (ch === '/') state = 'selfClosing';
				i++;
				break;
			case 'beforeAttr':
				if (ws) {
					i++;
					break;
				}
				if (ch === '/' || ch === '>') {
					state = 'afterAttrName';
					break;
				}
				if (ch === '=') {
					// Unexpected '=' starts an attribute name (with '=' as its first char).
					state = 'attrName';
					i++;
					break;
				}
				state = 'attrName';
				break;
			case 'attrName':
				if (ws || ch === '/' || ch === '>') {
					state = 'afterAttrName';
					break;
				}
				if (ch === '=') state = 'beforeValue';
				i++;
				break;
			case 'afterAttrName':
				if (ws) {
					i++;
					break;
				}
				if (ch === '/') {
					state = 'selfClosing';
					i++;
					break;
				}
				if (ch === '=') {
					state = 'beforeValue';
					i++;
					break;
				}
				if (ch === '>') return i;
				state = 'attrName';
				break;
			case 'beforeValue':
				if (ws) {
					i++;
					break;
				}
				if (ch === '>') return i;
				if (ch === '"') {
					state = 'double';
					i++;
					break;
				}
				if (ch === "'") {
					state = 'single';
					i++;
					break;
				}
				state = 'unquoted';
				break;
			case 'unquoted':
				if (ch === '>') return i;
				if (ws) state = 'beforeAttr';
				i++;
				break;
			case 'double':
				if (ch === '"') state = 'afterQuoted';
				i++;
				break;
			case 'single':
				if (ch === "'") state = 'afterQuoted';
				i++;
				break;
			case 'afterQuoted':
				if (ws) {
					state = 'beforeAttr';
					i++;
					break;
				}
				if (ch === '/') {
					state = 'selfClosing';
					i++;
					break;
				}
				if (ch === '>') return i;
				state = 'beforeAttr';
				break;
			case 'selfClosing':
				if (ch === '>') return i;
				state = 'beforeAttr';
				break;
		}
	}
	return -1;
}

