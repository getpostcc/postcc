<!--
	Connecting an AI assistant from the home page: most people will publish by
	asking their assistant, so the address is here instead of three clicks into
	Settings. It leaves once an assistant has called in, or when dismissed.
-->
<script lang="ts">
	import { Button } from '@openpost/ui/components/button';
	import { ThemeIcon } from '@openpost/ui/themes/icons/index';
	import AssistantAddress from '#lib/components/assistant-address.svelte';
	import { resolveAppPath } from '#lib/app-path.ts';
	import { m } from '#lib/paraglide/messages.js';

	let { ondismiss }: { ondismiss: () => void } = $props();
</script>

<section
	class="rounded-xl border bg-card p-4 md:p-5"
	aria-labelledby="home-assistant-title"
	data-testid="home-assistant"
>
	<div class="flex items-start justify-between gap-3">
		<div class="min-w-0">
			<h2 id="home-assistant-title" class="text-lg font-semibold">{m.home_assistant_title()}</h2>
			<p class="mt-1 text-sm text-muted-foreground">{m.settings_ai_assistant_intro()}</p>
		</div>
		<Button
			variant="ghost"
			size="icon"
			class="-me-2 -mt-1 size-11 shrink-0 md:size-9"
			aria-label={m.common_dismiss()}
			title={m.common_dismiss()}
			onclick={ondismiss}
		>
			<ThemeIcon role="close" class="size-4" />
		</Button>
	</div>
	<div class="mt-4 grid gap-4 lg:grid-cols-2 lg:gap-6">
		<AssistantAddress id="home-assistant-address" />
		<ol class="list-decimal space-y-1.5 ps-5 text-sm">
			<li>{m.settings_ai_assistant_step_add()}</li>
			<li>{m.settings_ai_assistant_step_sign_in()}</li>
			<li>{m.settings_ai_assistant_step_ask()}</li>
		</ol>
	</div>
	<Button
		variant="outline"
		size="sm"
		class="mt-4 min-h-11 md:min-h-9"
		href={resolveAppPath('/settings?tab=assistant')}
	>
		{m.home_assistant_steps()}
	</Button>
</section>
