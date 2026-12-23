<!--
	A colour chosen in one press: a row of everyday colours, a Custom button that
	opens a colour area with a hue slider, and a field for a typed #RRGGBB value.
	For a colour picked among many while designing, use the shared colour picker.
-->
<script lang="ts">
	import { untrack } from 'svelte';
	import * as Popover from '@openpost/ui/components/popover';
	import { Input } from '@openpost/ui/components/input';
	import { Slider } from '@openpost/ui/components/slider';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { hexToRGB, normalizeHex, parseHexColor, rgbToHex } from '@openpost/ui/color';
	import { m } from '#lib/paraglide/messages.js';

	interface Swatch {
		name: string;
		value: string;
	}
	interface HSV {
		h: number;
		s: number;
		v: number;
	}

	let {
		id,
		label,
		value,
		swatches,
		brandColors = [],
		disabled = false,
		onChange
	}: {
		/** The id of the typed field, for the visible label. */
		id: string;
		label: string;
		value: string;
		swatches: readonly Swatch[];
		/** The Workspace's own colours, offered beside the colour area. */
		brandColors?: readonly Swatch[];
		disabled?: boolean;
		onChange: (value: string) => void;
	} = $props();

	const current = $derived(normalizeHex(value));
	const isSwatch = $derived(swatches.some((swatch) => normalizeHex(swatch.value) === current));

	let hexInput = $state('');
	let hexInvalid = $state(false);
	let hsv = $state<HSV>({ h: 0, s: 0, v: 0 });
	const errorId = $derived(`${id}-error`);

	function hsvToHex({ h, s, v }: HSV): string {
		const chroma = (v / 100) * (s / 100);
		const sector = (h % 360) / 60;
		const second = chroma * (1 - Math.abs((sector % 2) - 1));
		const [r, g, b] =
			sector < 1
				? [chroma, second, 0]
				: sector < 2
					? [second, chroma, 0]
					: sector < 3
						? [0, chroma, second]
						: sector < 4
							? [0, second, chroma]
							: sector < 5
								? [second, 0, chroma]
								: [chroma, 0, second];
		const base = v / 100 - chroma;
		return rgbToHex({
			r: Math.round((r + base) * 255),
			g: Math.round((g + base) * 255),
			b: Math.round((b + base) * 255)
		});
	}

	// A grey has no hue of its own, so it keeps the one the slider shows.
	function hexToHSV(hex: string, hue: number): HSV {
		const { r, g, b } = hexToRGB(hex);
		const max = Math.max(r, g, b);
		const delta = max - Math.min(r, g, b);
		let h = hue;
		if (delta > 0) {
			h =
				max === r
					? ((g - b) / delta + 6) % 6
					: max === g
						? (b - r) / delta + 2
						: (r - g) / delta + 4;
			h *= 60;
		}
		return { h, s: max === 0 ? 0 : (delta / max) * 100, v: (max / 255) * 100 };
	}

	// The typed field and the colour area follow the stored colour, unless they already show it.
	$effect(() => {
		const stored = current;
		untrack(() => {
			if (parseHexColor(hexInput) !== stored) {
				hexInput = stored.toUpperCase();
				hexInvalid = false;
			}
			if (hsvToHex(hsv) !== stored) hsv = hexToHSV(stored, hsv.h);
		});
	});

	function pick(hex: string) {
		if (disabled) return;
		onChange(normalizeHex(hex));
	}

	function setHSV(next: HSV) {
		if (disabled) return;
		hsv = next;
		onChange(hsvToHex(next));
	}

	function commitHex() {
		const parsed = parseHexColor(hexInput);
		if (!parsed) {
			hexInvalid = true;
			return;
		}
		hexInvalid = false;
		// The field shows the colour the way it is stored, however it was typed.
		hexInput = parsed.toUpperCase();
		onChange(parsed);
	}

	const clamp = (number: number) => Math.max(0, Math.min(100, number));

	function areaPoint(event: PointerEvent & { currentTarget: HTMLElement }) {
		const rect = event.currentTarget.getBoundingClientRect();
		setHSV({
			h: hsv.h,
			s: clamp(((event.clientX - rect.left) / rect.width) * 100),
			v: clamp(100 - ((event.clientY - rect.top) / rect.height) * 100)
		});
	}

	function areaKey(event: KeyboardEvent) {
		const step = event.shiftKey ? 10 : 1;
		let { s, v } = hsv;
		if (event.key === 'ArrowLeft') s -= step;
		else if (event.key === 'ArrowRight') s += step;
		else if (event.key === 'ArrowUp') v += step;
		else if (event.key === 'ArrowDown') v -= step;
		else return;
		event.preventDefault();
		setHSV({ h: hsv.h, s: clamp(s), v: clamp(v) });
	}
</script>

{#snippet swatchButton(swatch: Swatch, size: string)}
	{@const selected = normalizeHex(swatch.value) === current}
	<button
		type="button"
		class={[
			'relative grid shrink-0 place-items-center rounded-full ring-1 ring-foreground/15 transition-transform ring-inset hover:scale-110 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:scale-100 motion-reduce:transition-none motion-reduce:hover:scale-100',
			size,
			selected && 'outline-2 outline-offset-2 outline-foreground'
		]}
		style:background-color={swatch.value}
		title={swatch.name}
		aria-label={swatch.name}
		aria-pressed={selected}
		{disabled}
		onclick={() => pick(swatch.value)}
	>
		{#if selected}
			<span class="grid size-5 place-items-center rounded-full bg-background text-foreground">
				<ThemeIcon role="check" class="size-3.5" />
			</span>
		{/if}
	</button>
{/snippet}

<div role="group" aria-label={label} class="space-y-2" data-testid="color-swatch-field">
	<div class="flex flex-wrap items-center gap-x-2.5 gap-y-3">
		{#each swatches as swatch (swatch.value)}
			{@render swatchButton(swatch, 'size-9 [@media(pointer:coarse)]:size-11')}
		{/each}
	</div>
	<div class="flex flex-wrap items-center gap-2">
		<Popover.Root>
			<Popover.Trigger>
				{#snippet child({ props })}
					<button
						{...props}
						type="button"
						class={[
							'flex h-9 items-center gap-2 rounded-md border bg-background ps-1.5 pe-3 text-sm transition-colors hover:border-foreground/40 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:cursor-not-allowed disabled:opacity-50 [@media(pointer:coarse)]:h-11',
							isSwatch ? 'border-input' : 'border-foreground font-medium'
						]}
						{disabled}
						data-testid="color-swatch-custom"
					>
						<!-- Until a colour of the person's own is chosen, the mark shows that any colour can be. -->
						<span
							class="size-6 shrink-0 rounded-full ring-1 ring-foreground/15 ring-inset"
							style:background={isSwatch
								? 'conic-gradient(#ef4444, #eab308, #22c55e, #06b6d4, #3b82f6, #a855f7, #ef4444)'
								: current}
						></span>
						{m.composer_repost_custom()}
					</button>
				{/snippet}
			</Popover.Trigger>
			<Popover.Content align="start" class="w-[min(17rem,calc(100vw-1rem))] space-y-3 p-3">
				<!-- Pixel geometry: saturation runs left to right in every language. -->
				<div
					dir="ltr"
					role="slider"
					tabindex="0"
					class="relative h-40 w-full cursor-crosshair touch-none rounded-md ring-1 ring-foreground/15 ring-inset focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
					style:background={`linear-gradient(to top, #000, transparent), linear-gradient(to right, #fff, hsl(${hsv.h} 100% 50%))`}
					aria-label={`${m.common_saturation()} · ${m.common_brightness()}`}
					aria-valuemin={0}
					aria-valuemax={100}
					aria-valuenow={Math.round(hsv.s)}
					aria-valuetext={`${m.common_saturation()} ${Math.round(hsv.s)}%, ${m.common_brightness()} ${Math.round(hsv.v)}%`}
					data-testid="color-swatch-area"
					onpointerdown={(event) => {
						event.currentTarget.setPointerCapture(event.pointerId);
						areaPoint(event);
					}}
					onpointermove={(event) => {
						if (event.currentTarget.hasPointerCapture(event.pointerId)) areaPoint(event);
					}}
					onkeydown={areaKey}
				>
					<span
						class="pointer-events-none absolute size-4 -translate-x-1/2 -translate-y-1/2 rounded-full border-2 border-white shadow-[0_0_0_1px_rgb(0_0_0/0.4)]"
						style:left={`${hsv.s}%`}
						style:top={`${100 - hsv.v}%`}
						style:background-color={current}
					></span>
				</div>
				<Slider
					dir="ltr"
					value={Math.round(hsv.h)}
					min={0}
					max={360}
					step={1}
					ariaLabel={m.common_hue()}
					trackClass="[background:linear-gradient(90deg,#ef4444,#eab308,#22c55e,#06b6d4,#3b82f6,#a855f7,#ef4444)]"
					rangeClass="bg-transparent"
					onValueChange={(hue) => setHSV({ ...hsv, h: hue })}
					onValueCommit={(hue) => setHSV({ ...hsv, h: hue })}
				/>
				{#if brandColors.length > 0}
					<div class="space-y-1.5">
						<p class="text-xs font-medium text-muted-foreground">{m.image_editor_brand_colors()}</p>
						<div class="flex flex-wrap gap-2">
							{#each brandColors as swatch (swatch.value)}
								{@render swatchButton(swatch, 'size-7 [@media(pointer:coarse)]:size-11')}
							{/each}
						</div>
					</div>
				{/if}
			</Popover.Content>
		</Popover.Root>
		<Input
			{id}
			bind:value={hexInput}
			dir="ltr"
			class="h-9 w-28 font-mono uppercase [@media(pointer:coarse)]:h-11"
			maxlength={9}
			spellcheck={false}
			autocomplete="off"
			placeholder="#RRGGBB"
			{disabled}
			aria-invalid={hexInvalid || undefined}
			aria-describedby={hexInvalid ? errorId : undefined}
			oninput={() => (hexInvalid = false)}
			onchange={commitHex}
			onkeydown={(event) => {
				if (event.key === 'Enter') {
					event.preventDefault();
					commitHex();
				}
			}}
		/>
	</div>
	{#if hexInvalid}
		<p id={errorId} class="text-xs text-destructive" role="alert">
			{m.color_picker_hex_invalid()}
		</p>
	{/if}
</div>
