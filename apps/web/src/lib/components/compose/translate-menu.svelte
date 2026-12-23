<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import * as DropdownMenu from '@openpost/ui/components/dropdown-menu';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { getCurrentLocale } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { TRANSLATION_LANGUAGES, translationLanguageName } from './translation-fields';

	interface Props {
		busy: boolean;
		disabled: boolean;
		onTranslate: (language: string) => void;
	}

	let { busy, disabled, onTranslate }: Props = $props();

	const languages = $derived.by(() => {
		const locale = getCurrentLocale();
		return TRANSLATION_LANGUAGES.map((tag) => ({
			tag,
			name: translationLanguageName(tag, locale)
		}));
	});
</script>

<DropdownMenu.Root>
	<DropdownMenu.Trigger>
		{#snippet child({ props })}
			<Button
				{...props}
				type="button"
				variant="ghost"
				size="sm"
				class="-ms-2 text-muted-foreground"
				disabled={disabled || busy}
				aria-busy={busy}
				data-testid="composer-translate"
			>
				<ThemeIcon role="language" class="size-3.5" />
				{busy ? m.compose_translating() : m.compose_translate()}
			</Button>
		{/snippet}
	</DropdownMenu.Trigger>
	<DropdownMenu.Content class="max-h-72 w-48 overflow-y-auto" align="start">
		<DropdownMenu.Label>{m.compose_translate_into()}</DropdownMenu.Label>
		{#each languages as language (language.tag)}
			<DropdownMenu.Item lang={language.tag} onSelect={() => onTranslate(language.tag)}>
				{language.name}
			</DropdownMenu.Item>
		{/each}
	</DropdownMenu.Content>
</DropdownMenu.Root>
