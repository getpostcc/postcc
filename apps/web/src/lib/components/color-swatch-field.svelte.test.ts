import { afterEach, expect, it, vi } from 'vitest';
import { page, userEvent } from 'vitest/browser';
import { cleanup, render } from 'vitest-browser-svelte';
import ColorSwatchField from './color-swatch-field.svelte';
import '../../routes/layout.css';

afterEach(cleanup);

const swatches = [
	{ name: 'Blue', value: '#2563eb' },
	{ name: 'Orange', value: '#f97316' },
	{ name: 'Slate', value: '#475569' }
];

// The field shows the colour its owner stores, as the settings page does.
function renderField(initial: string) {
	const onChange = vi.fn((value: string) => void screen.rerender({ value }));
	const screen = render(ColorSwatchField, {
		id: 'workspace-color',
		label: 'Workspace color',
		value: initial,
		swatches,
		onChange
	});
	return onChange;
}

it('picks an everyday colour in one press and shows which one is chosen', async () => {
	const onChange = renderField('#F97316');
	const field = page.getByRole('group', { name: 'Workspace color' });
	const pressed = (name: string) => field.getByRole('button', { name, exact: true });
	// The stored colour is matched whatever its letter case.
	await expect.element(pressed('Orange')).toHaveAttribute('aria-pressed', 'true');
	await expect.element(pressed('Blue')).toHaveAttribute('aria-pressed', 'false');
	await expect.element(page.getByRole('textbox')).toHaveValue('#F97316');

	await pressed('Blue').click();
	expect(onChange).toHaveBeenLastCalledWith('#2563eb');
	await expect.element(pressed('Blue')).toHaveAttribute('aria-pressed', 'true');
	await expect.element(pressed('Orange')).toHaveAttribute('aria-pressed', 'false');
	await expect.element(page.getByRole('textbox')).toHaveValue('#2563EB');
});

it('takes a typed #RRGGBB value and refuses one that is not a colour', async () => {
	const onChange = renderField('#2563eb');
	const typed = page.getByRole('textbox');

	await typed.fill('#12ab9z');
	await userEvent.keyboard('{Enter}');
	expect(onChange).not.toHaveBeenCalled();
	await expect.element(page.getByRole('alert')).toHaveTextContent(/hex color/i);
	await expect.element(typed).toHaveAttribute('aria-invalid', 'true');
	// What was typed stays, to be corrected.
	await expect.element(typed).toHaveValue('#12ab9z');

	await typed.fill('12ab90');
	await userEvent.keyboard('{Enter}');
	expect(onChange).toHaveBeenCalledExactlyOnceWith('#12ab90');
	await expect.element(page.getByRole('alert')).not.toBeInTheDocument();
	await expect.element(typed).toHaveValue('#12AB90');
	// A colour outside the row belongs to Custom, and no everyday colour is marked.
	await expect
		.element(page.getByRole('button', { name: 'Blue', exact: true }))
		.toHaveAttribute('aria-pressed', 'false');
});

it('opens a colour area behind Custom and moves the colour with the arrow keys', async () => {
	const onChange = renderField('#ff0000');
	await expect.element(page.getByTestId('color-swatch-area')).not.toBeInTheDocument();

	await page.getByRole('button', { name: 'Custom', exact: true }).click();
	const area = page.getByTestId('color-swatch-area');
	await expect.element(area).toHaveAttribute('aria-valuenow', '100');
	// SAFETY: the colour area is a focusable div.
	(area.element() as HTMLElement).focus();

	// Pure red loses a hundredth of its saturation, then of its brightness; Shift moves ten at once.
	await userEvent.keyboard('{ArrowLeft}');
	expect(onChange).toHaveBeenLastCalledWith('#ff0303');
	await userEvent.keyboard('{ArrowDown}');
	expect(onChange).toHaveBeenLastCalledWith('#fc0303');
	await userEvent.keyboard('{Shift>}{ArrowLeft}{/Shift}');
	expect(onChange).toHaveBeenLastCalledWith('#fc1c1c');
	await expect.element(area).toHaveAttribute('aria-valuenow', '89');
	await expect.element(page.getByRole('textbox')).toHaveValue('#FC1C1C');

	// The hue slider turns the same saturation and brightness to another colour.
	const hue = page.getByRole('slider', { name: 'Hue' });
	// SAFETY: the hue slider is a range input.
	(hue.element() as HTMLElement).focus();
	await userEvent.keyboard('{ArrowRight}');
	await expect.poll(() => onChange.mock.lastCall?.[0]).toBe('#fc201c');
});
