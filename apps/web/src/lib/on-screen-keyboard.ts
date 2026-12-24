/**
 * Marks the document while a phone's on-screen keyboard is open, so layouts can give the
 * screen to the field being edited. `html[data-keyboard-open]` is set while a text field
 * has focus and the visual viewport has lost at least a keyboard's height. Browser bars
 * that collapse or expand change the height far less than that. `--keyboard-height` is the
 * room a `data-keyboard-room` element adds at its end, so its last line can be scrolled up.
 */
const KEYBOARD_MIN_HEIGHT = 150;
/** Room kept between the edited line and the edge of what is visible. */
const EDGE = 12;
/** Lines of a long field that are in view when the keyboard has opened. */
const LINES_IN_VIEW = 5;
/** How long the browser moves the page itself after the keyboard opened. */
const SETTLING_MS = 700;

type KeyboardViewport = Pick<VisualViewport, 'width' | 'height'> &
	Partial<Pick<VisualViewport, 'offsetTop' | 'scale'>> &
	EventTarget;

function editsText(element: Element | null): element is HTMLElement {
	if (!(element instanceof HTMLElement)) return false;
	if (element.isContentEditable) return true;
	if (element instanceof HTMLTextAreaElement) return !element.readOnly;
	if (!(element instanceof HTMLInputElement) || element.readOnly) return false;
	return ['text', 'search', 'email', 'url', 'tel', 'password', 'number'].includes(element.type);
}

/** The line with the caret; an empty line has no box of its own, so the field stands in for it. */
function caretBox(field: HTMLElement): { top: number; bottom: number } | null {
	if (!field.isContentEditable) return null;
	const selection = field.ownerDocument.getSelection();
	if (!selection?.rangeCount || !field.contains(selection.focusNode)) return null;
	const range = selection.getRangeAt(0);
	const box = range.getClientRects()[0];
	if (box?.height) return box;
	const node = selection.focusNode;
	const line = node instanceof Element ? node : node?.parentElement;
	return line && line !== field ? line.getBoundingClientRect() : null;
}

/** How far the page has to move so the edited line, and a few lines around it, can be seen. */
export function keyboardScroll(
	field: { top: number; bottom: number },
	caret: { top: number; bottom: number } | null,
	visible: { top: number; bottom: number },
	lineHeight: number,
	lines = LINES_IN_VIEW
): number {
	const top = visible.top + EDGE;
	const bottom = visible.bottom - EDGE;
	// A phone on its side shows less than that: the edited line comes before the ones above it.
	const wanted = Math.min(field.bottom - field.top, lineHeight * lines, bottom - top);
	const start = caret ? Math.max(field.top, caret.bottom - wanted) : field.top;
	const end = Math.max(caret?.bottom ?? 0, start + wanted);
	// Too low: bring the end up, but never push the start off the top.
	if (end > bottom) return Math.min(end - bottom, start - top);
	return start < top ? start - top : 0;
}

/** The elements a wide layout scrolls inside its fixed frame, from the field outwards. */
function framesAround(field: HTMLElement): HTMLElement[] {
	const frames: HTMLElement[] = [];
	for (let element = field.parentElement; element; element = element.parentElement) {
		if (element === field.ownerDocument.body) break;
		if (/auto|scroll/.test(getComputedStyle(element).overflowY)) frames.push(element);
	}
	return frames;
}

export function trackOnScreenKeyboard(
	viewport: KeyboardViewport | null = window.visualViewport,
	document: Document = window.document
): () => void {
	if (!viewport) return () => {};
	const root = document.documentElement;
	// Zooming in shows less of the page without the screen getting any smaller.
	const size = () => {
		const scale = viewport.scale ?? 1;
		return { width: viewport.width * scale, height: viewport.height * scale };
	};
	let { width, height: fullHeight } = size();
	// The tallest viewport seen at this width is the screen without a keyboard.
	let lowestHeight = fullHeight;
	let edited: HTMLElement | null = null;
	let openedAt = 0;

	const inPage = (field: HTMLElement | null): field is HTMLElement =>
		Boolean(field?.isConnected && !field.closest('[role="dialog"]'));
	/** Moves the field by scrolling what it sits in, and the page for the rest. */
	const scrollField = (field: HTMLElement, distance: number) => {
		for (const frame of framesAround(field)) {
			if (Math.abs(distance) < 1) return;
			const before = frame.scrollTop;
			frame.scrollTop = before + distance;
			distance -= frame.scrollTop - before;
		}
		if (Math.abs(distance) >= 1) document.defaultView?.scrollBy(0, distance);
	};

	/** A phone brings only the line with the caret above its keyboard; a text needs a few more. */
	const reveal = (lines = LINES_IN_VIEW) => {
		if (!inPage(edited) || edited instanceof HTMLInputElement) return;
		const caret = caretBox(edited);
		// A plain text area does not say where its caret is: the browser follows that one.
		if (lines === 1 && !caret) return;
		const top = viewport.offsetTop ?? 0;
		const frame = framesAround(edited)[0]?.getBoundingClientRect();
		scrollField(
			edited,
			keyboardScroll(
				edited.getBoundingClientRect(),
				caret,
				{
					top: Math.max(top, frame?.top ?? top),
					bottom: Math.min(top + viewport.height, frame?.bottom ?? Infinity)
				},
				parseFloat(getComputedStyle(edited).lineHeight) || 24,
				lines
			)
		);
	};

	/** The header above the field leaves and returns with the keyboard; the field stays put. */
	const toggle = (open: boolean) => {
		const before = inPage(edited) ? edited.getBoundingClientRect().top : null;
		root.toggleAttribute('data-keyboard-open', open);
		if (before !== null && inPage(edited))
			scrollField(edited, edited.getBoundingClientRect().top - before);
		openedAt = open ? Date.now() : 0;
	};

	const update = () => {
		const active = document.activeElement;
		const editing = editsText(active);
		const now = size();
		if (Math.abs(now.width - width) > 1) {
			width = now.width;
			// A phone that is turned while somebody types keeps its keyboard, and the height
			// without one is not known at this width yet.
			fullHeight =
				now.height + (editing && root.hasAttribute('data-keyboard-open') ? KEYBOARD_MIN_HEIGHT : 0);
			lowestHeight = now.height;
		}
		lowestHeight = Math.min(lowestHeight, now.height);
		if (now.height - lowestHeight >= KEYBOARD_MIN_HEIGHT) {
			fullHeight = now.height;
			lowestHeight = now.height;
		}
		fullHeight = Math.max(fullHeight, now.height);
		const open = editing && fullHeight - now.height >= KEYBOARD_MIN_HEIGHT;
		if (editing) edited = active;
		if (open) root.style.setProperty('--keyboard-height', `${fullHeight - now.height}px`);
		else root.style.removeProperty('--keyboard-height');
		if (open !== root.hasAttribute('data-keyboard-open')) toggle(open);
		if (open) reveal();
	};
	// Focus leaves before the next element takes it, so read the result after both events.
	const updateAfterFocus = () => queueMicrotask(update);
	// The browser moves the page to the field on its own, often after the keyboard's height is known.
	const settle = () => {
		if (Date.now() - openedAt < SETTLING_MS) reveal();
	};
	const followCaret = () => {
		if (root.hasAttribute('data-keyboard-open')) requestAnimationFrame(() => reveal(1));
	};

	viewport.addEventListener('resize', update);
	viewport.addEventListener('scroll', settle);
	document.addEventListener('input', followCaret);
	document.addEventListener('focusin', updateAfterFocus);
	document.addEventListener('focusout', updateAfterFocus);
	update();
	return () => {
		viewport.removeEventListener('resize', update);
		viewport.removeEventListener('scroll', settle);
		document.removeEventListener('input', followCaret);
		document.removeEventListener('focusin', updateAfterFocus);
		document.removeEventListener('focusout', updateAfterFocus);
		root.removeAttribute('data-keyboard-open');
		root.style.removeProperty('--keyboard-height');
	};
}
