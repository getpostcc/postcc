<!--
	The platform's own first comment, posted under the post once it is out. It is
	a setting of the account's current format (control "follow_up"), so it shows
	only where that format offers one, and stays folded until the author opens it
	or it already has text.
-->
<script lang="ts">
	import { tick } from 'svelte';
	import { Button } from '@openpost/ui/components/button';
	import { Textarea } from '@openpost/ui/components/textarea';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import type { components } from '#lib/api/types.js';
	import type { ComposerSettings } from './modes';
	import { m } from '#lib/paraglide/messages.js';

	type SettingDefinition = components['schemas']['SettingDefinition'];

	interface Props {
		accountId: string;
		/** Every setting the account's current format offers. */
		settings: SettingDefinition[];
		values: ComposerSettings;
		onChange: (value: string) => void;
	}

	let { accountId, settings, values, onChange }: Props = $props();

	const offered = $derived(settings.some((setting) => setting.key === 'first_comment'));
	const value = $derived(String(values.first_comment ?? ''));
	let opened = $state(false);
	const id = $derived(`simple-first-comment-${accountId}`);
</script>

{#if offered}
	{#if opened || value}
		<div class="grid gap-1.5">
			<label class="text-sm font-medium" for={id}>{m.publishing_setting_first_comment()}</label>
			<Textarea
				{id}
				rows={2}
				{value}
				oninput={(event) => onChange(event.currentTarget.value)}
				aria-describedby={`${id}-hint`}
			/>
			<p id={`${id}-hint`} class="text-xs text-muted-foreground">
				{m.simple_compose_first_comment_hint()}
			</p>
		</div>
	{:else}
		<Button
			type="button"
			variant="ghost"
			size="sm"
			class="-ms-2 text-muted-foreground"
			onclick={async () => {
				opened = true;
				await tick();
				document.getElementById(id)?.focus();
			}}
		>
			<ThemeIcon role="add" class="size-4" />
			{m.simple_compose_first_comment_add()}
		</Button>
	{/if}
{/if}
