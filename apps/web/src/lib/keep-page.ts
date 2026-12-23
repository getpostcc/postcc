let holds = 0;

/**
 * Keeps the page from reloading by itself while somebody works on it, even when all of it is saved:
 * a reload would still take the work off the screen. Returns the way to let go.
 */
export function keepPage(): () => void {
	let held = true;
	holds += 1;
	return () => {
		if (held) holds -= 1;
		held = false;
	};
}

export function pageIsKept(): boolean {
	return holds > 0;
}
