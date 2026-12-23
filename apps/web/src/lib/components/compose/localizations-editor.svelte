<!--
	Edits a destination's other-language versions: one language each, with its
	own title, description or caption, and link. The main-language copy stays in
	the destination's own fields; this control never changes it.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import { Textarea } from '@openpost/ui/components/textarea';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import AppSelect from '#lib/components/app-select.svelte';
	import { getLocaleTag } from '#lib/i18n.ts';
	import { m } from '#lib/paraglide/messages.js';
	import {
		isWebLink,
		languageLabel,
		LOCALIZED_COPY_MAX_ENTRIES,
		LOCALIZED_TITLE_MAX,
		TIKTOK_CAPTION_MAX,
		localizedDescriptionUsage,
		parseLocalizedCopy,
		serializeLocalizedCopy,
		type LocalizedCopyEntry
	} from '#lib/localized-copy.ts';
	import { createAIAvailability } from '#lib/ai-availability.ts';
	import { translatePostCopy } from '#lib/post-builder/client.ts';
	import { translationErrorText } from './text-translation.svelte';

	interface Props {
		id: string;
		value: string;
		/** Provider key; decides the fields and limits each version has. */
		provider: string;
		/** Language tags the destination offers. */
		languages: string[];
		/** Language of the destination's main copy. */
		mainLanguage: string;
		/** The main-language copy and the workspace to translate it in. Leave out to hide AI filling. */
		translation?: { workspaceId: string; title: string; description: string };
		onChange: (value: string) => void;
	}

	let { id, value, provider, languages, mainLanguage, translation, onChange }: Props = $props();

	const aiWriting = createAIAvailability();
	const entries = $derived(parseLocalizedCopy(value));
	const locale = $derived(getLocaleTag());
	const hasTitle = $derived(provider !== 'tiktok');
	const sameLanguage = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

	function unusedLanguages(current: LocalizedCopyEntry[], keep = ''): string[] {
		return languages.filter(
			(tag) =>
				sameLanguage(tag, keep) ||
				(!sameLanguage(tag, mainLanguage) &&
					!current.some((entry) => sameLanguage(entry.language, tag)))
		);
	}

	function languageOptions(current: LocalizedCopyEntry[], keep: string) {
		const tags = unusedLanguages(current, keep);
		// Keep a stored language that is no longer offered so the row stays readable.
		if (keep && !tags.some((tag) => sameLanguage(tag, keep))) tags.unshift(keep);
		return tags.map((tag) => ({ value: tag, label: languageLabel(tag, locale) }));
	}

	function update(
		current: LocalizedCopyEntry[],
		index: number,
		patch: Partial<LocalizedCopyEntry>
	) {
		onChange(
			serializeLocalizedCopy(
				current.map((entry, position) => (position === index ? { ...entry, ...patch } : entry))
			)
		);
	}

	function add(current: LocalizedCopyEntry[]) {
		const [next] = unusedLanguages(current);
		if (!next) return;
		onChange(serializeLocalizedCopy([...current, { language: next }]));
	}

	function remove(current: LocalizedCopyEntry[], index: number) {
		onChange(serializeLocalizedCopy(current.filter((_, position) => position !== index)));
	}

	let translatingLanguage = $state('');
	let translateError = $state.raw<{ language: string; text: string } | null>(null);
	const mainCopyWritten = $derived(
		!!translation && ((hasTitle && !!translation.title.trim()) || !!translation.description.trim())
	);

	/** Fills one version with a translation of the main copy. The link stays as written. */
	async function translate(language: string) {
		if (!translation || translatingLanguage) return;
		const fields = [
			...(hasTitle && translation.title.trim()
				? [{ key: 'title', text: translation.title, max_characters: LOCALIZED_TITLE_MAX }]
				: []),
			...(translation.description.trim()
				? [
						provider === 'tiktok'
							? {
									key: 'description',
									text: translation.description,
									max_characters: TIKTOK_CAPTION_MAX
								}
							: { key: 'description', text: translation.description }
					]
				: [])
		];
		if (!fields.length) return;
		translatingLanguage = language;
		translateError = null;
		try {
			const translated = await translatePostCopy({
				workspaceId: translation.workspaceId,
				language,
				fields
			});
			// The versions may have changed while the translation was on its way.
			const latest = parseLocalizedCopy(value) ?? [];
			const position = latest.findIndex((entry) => sameLanguage(entry.language, language));
			if (position < 0) return;
			const text = (key: string) => translated.find((field) => field.key === key)?.text;
			update(latest, position, {
				title: text('title') ?? latest[position]?.title,
				description: text('description') ?? latest[position]?.description
			});
		} catch (cause) {
			translateError = { language, text: translationErrorText(cause) };
		} finally {
			translatingLanguage = '';
		}
	}
</script>

<div
	{id}
	role="group"
	aria-label={m.publishing_setting_localizations()}
	class="mt-2 space-y-3"
	data-testid="localizations-editor"
>
	{#if entries === null}
		<p class="text-sm text-destructive" role="alert">{m.localized_copy_unreadable()}</p>
		<Button type="button" variant="outline" class="min-h-11" onclick={() => onChange('')}>
			{m.localized_copy_clear()}
		</Button>
	{:else}
		<p class="text-xs text-muted-foreground">
			{m.publishing_setting_default_language()}: <bdi>{languageLabel(mainLanguage, locale)}</bdi>.
			{provider === 'tiktok' ? m.localized_copy_note_single() : m.localized_copy_note_native()}
		</p>
		{#each entries as entry, index (index)}
			{@const usage = localizedDescriptionUsage(provider, entry)}
			{@const titleLength = Array.from(entry.title ?? '').length}
			<fieldset class="space-y-3 rounded-md border p-3" data-testid="localization-entry">
				<legend class="sr-only">{languageLabel(entry.language, locale)}</legend>
				<div class="flex items-end gap-2">
					<div class="min-w-0 flex-1">
						<label class="text-xs font-medium" for={`${id}-${index}-language`}>
							{m.common_language()}
						</label>
						<AppSelect
							id={`${id}-${index}-language`}
							ariaLabel={m.common_language()}
							class="mt-1 h-11 w-full"
							value={entry.language}
							options={languageOptions(entries, entry.language)}
							onValueChange={(language) => update(entries, index, { language })}
						/>
					</div>
					<Button
						type="button"
						variant="outline"
						class="min-h-11 shrink-0"
						onclick={() => remove(entries, index)}
					>
						<ThemeIcon role="delete" class="size-4" />
						{m.common_remove()}
					</Button>
				</div>
				{#if translation && aiWriting.available}
					<div>
						<Button
							type="button"
							variant="outline"
							class="min-h-11"
							disabled={!mainCopyWritten || !!translatingLanguage}
							aria-busy={translatingLanguage === entry.language}
							title={mainCopyWritten ? undefined : m.localized_copy_translate_empty()}
							data-testid="localization-translate"
							onclick={() => void translate(entry.language)}
						>
							<ThemeIcon role="language" class="size-4" />
							{translatingLanguage === entry.language
								? m.compose_translating()
								: m.localized_copy_translate()}
						</Button>
						{#if translateError?.language === entry.language}
							<p class="mt-1 text-xs text-destructive" role="alert">{translateError.text}</p>
						{/if}
					</div>
				{/if}
				{#if hasTitle}
					<div>
						<div class="flex items-baseline justify-between gap-2">
							<label class="text-xs font-medium" for={`${id}-${index}-title`}>
								{m.workflows_sample_title()}
								<span class="text-destructive" aria-hidden="true">*</span>
							</label>
							<span
								class="text-xs tabular-nums"
								class:text-destructive={titleLength > LOCALIZED_TITLE_MAX}
								class:text-muted-foreground={titleLength <= LOCALIZED_TITLE_MAX}
							>
								{titleLength}/{LOCALIZED_TITLE_MAX}
							</span>
						</div>
						<Input
							id={`${id}-${index}-title`}
							class="mt-1 h-11"
							value={entry.title ?? ''}
							aria-invalid={titleLength > LOCALIZED_TITLE_MAX || /[<>]/.test(entry.title ?? '')}
							oninput={(event) => update(entries, index, { title: event.currentTarget.value })}
						/>
					</div>
				{/if}
				<div>
					<div class="flex items-baseline justify-between gap-2">
						<label class="text-xs font-medium" for={`${id}-${index}-description`}>
							{hasTitle ? m.common_description() : m.localized_copy_caption()}
							{#if !hasTitle}
								<span class="text-destructive" aria-hidden="true">*</span>
							{/if}
						</label>
						<span
							class="text-xs tabular-nums"
							class:text-destructive={usage.over}
							class:text-muted-foreground={!usage.over}
						>
							{usage.count}/{usage.limit}
						</span>
					</div>
					<Textarea
						id={`${id}-${index}-description`}
						class="mt-1 min-h-24"
						value={entry.description ?? ''}
						aria-invalid={usage.over}
						oninput={(event) => update(entries, index, { description: event.currentTarget.value })}
					/>
				</div>
				<div>
					<label class="text-xs font-medium" for={`${id}-${index}-link`}>
						{m.publishing_setting_cta_link()}
					</label>
					<Input
						id={`${id}-${index}-link`}
						class="mt-1 h-11"
						type="url"
						inputmode="url"
						placeholder="https://"
						value={entry.link ?? ''}
						aria-invalid={!isWebLink(entry.link ?? '')}
						oninput={(event) => update(entries, index, { link: event.currentTarget.value })}
					/>
					{#if !isWebLink(entry.link ?? '')}
						<p class="mt-1 text-xs text-destructive">{m.localized_copy_link_invalid()}</p>
					{/if}
				</div>
			</fieldset>
		{/each}
		{#if entries.length < LOCALIZED_COPY_MAX_ENTRIES && unusedLanguages(entries).length > 0}
			<Button type="button" variant="outline" class="min-h-11" onclick={() => add(entries)}>
				<ThemeIcon role="add" class="size-4" />
				{m.localized_copy_add_language()}
			</Button>
		{/if}
	{/if}
</div>
