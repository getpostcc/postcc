<script lang="ts" module>
	import type { HTMLInputAttributes } from 'svelte/elements';

	/** One credential the provider needs. `value` is a getter and setter over the owner's state. */
	export interface CredentialField {
		id: string;
		label: string;
		value: string;
		kind?: 'text' | 'password' | 'textarea';
		placeholder?: string;
		autocomplete?: HTMLInputAttributes['autocomplete'];
		help?: string;
		/** What is wrong with a filled-in value, or an empty string. */
		check?: (value: string) => string;
	}
</script>

<script lang="ts">
	import type { Snippet } from 'svelte';
	import * as Dialog from '@openpost/ui/components/dialog';
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import { Textarea } from '@openpost/ui/components/textarea';
	import FormField from '#lib/components/form-field.svelte';
	import InlineNotice from '#lib/components/inline-notice.svelte';
	import { m } from '#lib/paraglide/messages.js';

	/**
	 * The connect dialog for providers that take typed credentials (Bluesky,
	 * dev/null, Discord webhooks, Mastodon and Pixelfed servers). Every field is
	 * required and checked under the field before the owner's submit runs.
	 */
	interface Props {
		open?: boolean;
		title: string;
		description?: string;
		fields: CredentialField[];
		loading: boolean;
		error: string;
		loadingLabel?: string;
		wide?: boolean;
		/** Content above the fields, such as an alternative way to connect. */
		intro?: Snippet;
		/** Extra footer actions between Cancel and Connect. */
		actions?: Snippet;
		onSubmit: () => void;
		onErrorDismiss: () => void;
	}

	let {
		open = $bindable(false),
		title,
		description,
		fields,
		loading,
		error,
		loadingLabel = m.common_connecting(),
		wide = false,
		intro,
		actions,
		onSubmit,
		onErrorDismiss
	}: Props = $props();

	let touched = $state(false);
	$effect(() => {
		if (!open) touched = false;
	});

	// The prominent button is the one to press next. That is Connect once every field is right;
	// before that it may be a button of the steps above the fields.
	const ready = $derived(fields.every((field) => !problem(field)));

	function problem(field: CredentialField) {
		return field.value.trim() ? (field.check?.(field.value) ?? '') : m.accounts_field_required();
	}
</script>

<Dialog.Root bind:open>
	<Dialog.Content class={wide ? 'sm:max-w-lg' : 'sm:max-w-md'}>
		<Dialog.Header>
			<Dialog.Title>{title}</Dialog.Title>
			{#if description}<Dialog.Description>{description}</Dialog.Description>{/if}
		</Dialog.Header>
		<form
			data-feedback-redact
			class="space-y-4"
			novalidate
			onsubmit={(event) => {
				event.preventDefault();
				touched = true;
				if (fields.some((field) => problem(field))) return;
				onSubmit();
			}}
		>
			{@render intro?.()}
			{#each fields as field (field.id)}
				<FormField
					id={field.id}
					label={field.label}
					description={field.help}
					error={problem(field)}
					{touched}
				>
					{#snippet children({ id, describedBy, invalid })}
						{#if field.kind === 'textarea'}
							<Textarea
								{id}
								aria-describedby={describedBy}
								aria-invalid={invalid}
								bind:value={field.value}
								placeholder={field.placeholder}
								rows={6}
								spellcheck={false}
								autocomplete="off"
							/>
						{:else}
							<Input
								{id}
								type={field.kind === 'password' ? 'password' : 'text'}
								aria-describedby={describedBy}
								aria-invalid={invalid}
								bind:value={field.value}
								placeholder={field.placeholder}
								autocomplete={field.autocomplete ?? 'off'}
								autocapitalize="none"
								spellcheck="false"
							/>
						{/if}
					{/snippet}
				</FormField>
			{/each}
			{#if error}
				<InlineNotice
					tone="error"
					message={error}
					dismissLabel={m.common_dismiss()}
					onDismiss={() => onErrorDismiss()}
				/>
			{/if}
			<Dialog.Footer>
				<Dialog.Close>
					{#snippet child({ props })}
						<Button {...props} variant="outline" type="button">{m.common_cancel()}</Button>
					{/snippet}
				</Dialog.Close>
				{@render actions?.()}
				<Button type="submit" variant={ready ? 'default' : 'outline'} disabled={loading}>
					{loading ? loadingLabel : m.common_connect()}
				</Button>
			</Dialog.Footer>
		</form>
	</Dialog.Content>
</Dialog.Root>
