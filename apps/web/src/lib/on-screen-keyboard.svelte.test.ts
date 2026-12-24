import { afterEach, expect, it } from 'vitest';
import { keyboardScroll, trackOnScreenKeyboard } from './on-screen-keyboard';

class FakeViewport extends EventTarget {
	constructor(
		public width: number,
		public height: number
	) {
		super();
	}
	resize(width: number, height: number) {
		this.width = width;
		this.height = height;
		this.dispatchEvent(new Event('resize'));
	}
}

let stop = () => {};
afterEach(() => {
	stop();
	document.body.replaceChildren();
});

const keyboardOpen = () => document.documentElement.hasAttribute('data-keyboard-open');

function field(html: string) {
	const template = document.createElement('template');
	template.innerHTML = html;
	const element = template.content.firstElementChild;
	if (!(element instanceof HTMLElement)) throw new Error('The fixture must be one HTML element.');
	document.body.append(element);
	return element;
}

it('marks the document while a text field has focus and the keyboard takes the screen', async () => {
	const viewport = new FakeViewport(390, 844);
	stop = trackOnScreenKeyboard(viewport, document);
	const editor = field('<div contenteditable="true">Draft</div>');

	editor.focus();
	await Promise.resolve();
	expect(keyboardOpen()).toBe(false);

	viewport.resize(390, 500);
	expect(keyboardOpen()).toBe(true);

	editor.blur();
	await Promise.resolve();
	expect(keyboardOpen()).toBe(false);
});

it('ignores browser bars and controls that do not raise a keyboard', async () => {
	const viewport = new FakeViewport(390, 780);
	stop = trackOnScreenKeyboard(viewport, document);
	const input = field('<input type="text" />');
	input.focus();
	await Promise.resolve();
	viewport.resize(390, 844);
	viewport.resize(390, 760);
	expect(keyboardOpen()).toBe(false);

	const checkbox = field('<input type="checkbox" />');
	checkbox.focus();
	await Promise.resolve();
	viewport.resize(390, 480);
	expect(keyboardOpen()).toBe(false);
});

it('measures again after the screen rotates', async () => {
	const viewport = new FakeViewport(390, 844);
	stop = trackOnScreenKeyboard(viewport, document);
	field('<textarea></textarea>').focus();
	await Promise.resolve();
	viewport.resize(844, 390);
	expect(keyboardOpen()).toBe(false);
	viewport.resize(844, 200);
	expect(keyboardOpen()).toBe(true);
});

it('stays open when the phone is turned while somebody types', async () => {
	const viewport = new FakeViewport(390, 844);
	stop = trackOnScreenKeyboard(viewport, document);
	const text = field('<textarea></textarea>');
	text.focus();
	await Promise.resolve();
	viewport.resize(390, 500);
	viewport.resize(844, 200);
	expect(keyboardOpen()).toBe(true);
	// The keyboard goes while the field keeps its focus.
	viewport.resize(844, 390);
	expect(keyboardOpen()).toBe(false);
	viewport.resize(844, 200);
	expect(keyboardOpen()).toBe(true);
	text.blur();
	await Promise.resolve();
	expect(keyboardOpen()).toBe(false);
});

it('brings a few lines of the field above the keyboard, and the caret always', () => {
	const visible = { top: 0, bottom: 500 };
	// Only the first line of an empty field peeks out: five lines come into view.
	expect(keyboardScroll({ top: 470, bottom: 650 }, null, visible, 24)).toBe(470 + 120 - 488);
	// Everything is in view already.
	expect(keyboardScroll({ top: 200, bottom: 380 }, null, visible, 24)).toBe(0);
	// The caret is far down a long text: its line decides.
	expect(keyboardScroll({ top: 100, bottom: 900 }, { top: 700, bottom: 724 }, visible, 24)).toBe(
		724 - 488
	);
	// The caret's line is above what can be seen.
	expect(keyboardScroll({ top: -400, bottom: 300 }, { top: -124, bottom: -100 }, visible, 24)).toBe(
		-100 - 120 - 12
	);
});

it('puts the edited line first where only a few lines fit', () => {
	// A phone on its side: 105 of its pixels are left, too few for five lines.
	const visible = { top: 200, bottom: 305 };
	const distance = keyboardScroll(
		{ top: 100, bottom: 400 },
		{ top: 330, bottom: 354 },
		visible,
		24
	);
	expect(354 - distance).toBeLessThanOrEqual(305 - 12);
	expect(330 - distance).toBeGreaterThanOrEqual(200 + 12);
});

it('tells the layout how much of it the keyboard covers', async () => {
	const viewport = new FakeViewport(844, 390);
	stop = trackOnScreenKeyboard(viewport, document);
	const covered = () => document.documentElement.style.getPropertyValue('--keyboard-height');
	const text = field('<textarea></textarea>');
	text.focus();
	await Promise.resolve();
	viewport.resize(844, 120);
	expect(covered()).toBe('270px');
	text.blur();
	await Promise.resolve();
	expect(covered()).toBe('');
});
