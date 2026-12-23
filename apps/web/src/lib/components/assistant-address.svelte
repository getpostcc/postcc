<!--
	The address an AI assistant connects to over MCP, with a copy button. Settings
	and the home page show the same field.
-->
<script lang="ts">
	import { browser } from '$app/env';
	import { Button } from '@openpost/ui/components/button';
	import { Input } from '@openpost/ui/components/input';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import { writeClipboardText } from '#lib/clipboard.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { showToast } from '#lib/toast.ts';

	let { id }: { id: string } = $props();

	// The server answers MCP on its own origin, so a self-hosted copy shows its own address.
	const address = $derived(browser ? `${location.origin}/mcp` : '/mcp');
	let copied = $state(false);

	async function copy() {
		try {
			await writeClipboardText(address);
			copied = true;
			setTimeout(() => (copied = false), 2000);
		} catch {
			showToast(m.settings_ai_assistant_copy_failed(), 'error');
		}
	}
</script>

<div class="grid gap-2">
	<label for={id} class="text-sm font-medium">
		{m.settings_ai_assistant_address()}
	</label>
	<div class="flex gap-2">
		<Input {id} value={address} readonly class="font-mono text-sm" />
		<Button type="button" variant="outline" class="shrink-0" onclick={copy}>
			<ThemeIcon role={copied ? 'check' : 'copy'} class="size-4" />
			{copied ? m.common_copied() : m.common_copy()}
		</Button>
	</div>
</div>
