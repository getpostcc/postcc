<!--
	Connecting an AI assistant (Claude, ChatGPT, Codex…) over MCP: the address to
	enter, the short version of the steps, and where the full guide and the list
	of signed-in assistants are. The help center article holds each assistant's
	exact steps, so they are written once.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import AssistantAddress from '#lib/components/assistant-address.svelte';
	import SectionHeader from '#lib/components/section-header.svelte';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { m } from '#lib/paraglide/messages.js';
	import { helpURL } from '#lib/product-site.ts';
</script>

<SectionHeader
	title={m.settings_ai_assistant()}
	description={m.settings_ai_assistant_intro()}
	class="mb-6"
/>

<section class="space-y-4 rounded-xl border bg-card p-4 sm:p-5">
	<AssistantAddress id="assistant-address-input" />
	<ol class="list-decimal space-y-1.5 ps-5 text-sm">
		<li>{m.settings_ai_assistant_step_add()}</li>
		<li>{m.settings_ai_assistant_step_sign_in()}</li>
		<li>{m.settings_ai_assistant_step_ask()}</li>
	</ol>
	<a
		href={helpURL('ai-assistant')}
		target="_blank"
		rel="noreferrer"
		class="inline-flex min-h-9 items-center gap-1.5 text-sm font-medium underline decoration-foreground/30 underline-offset-4 hover:decoration-foreground"
	>
		{m.settings_ai_assistant_guide()}
		<ThemeIcon role="external-link" class="size-3.5" />
	</a>
</section>

<section class="mt-6 space-y-2" aria-labelledby="assistant-access">
	<h3 id="assistant-access" class="text-sm font-medium">{m.settings_ai_assistant_access()}</h3>
	<p class="text-sm text-muted-foreground">{m.settings_ai_assistant_access_hint()}</p>
	<Button variant="outline" href={resolveAppPath('/settings?tab=developer')}>
		{m.settings_ai_assistant_manage()}
	</Button>
</section>

<section class="mt-6 space-y-2" aria-labelledby="assistant-developers">
	<h3 id="assistant-developers" class="text-sm font-medium">
		{m.settings_ai_assistant_developers()}
	</h3>
	<p class="text-sm text-muted-foreground">{m.settings_ai_assistant_developers_hint()}</p>
	<Button
		variant="outline"
		href={resolveAppPath('/settings?tab=developer')}
		data-testid="assistant-developer-link"
	>
		{m.settings_developer()}
	</Button>
</section>
