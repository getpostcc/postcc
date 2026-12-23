<!-- Says that something just pressed is on its way. It waits a moment first, so a quick load shows nothing. -->
<script lang="ts">
	import { ProtectedIcon } from '@openpost/ui/themes/icons/index';
	import { m } from '#lib/paraglide/messages.js';
	import { createDelayedVisibility } from '#lib/query/presentation.svelte.ts';

	const visible = createDelayedVisibility(() => true);
</script>

{#if visible.current}
	<p
		class="pointer-events-none fixed inset-x-0 top-[calc(env(safe-area-inset-top)+4rem)] z-50 mx-auto flex w-fit items-center gap-2 rounded-full border bg-popover px-4 py-2 text-sm text-popover-foreground shadow-md"
		role="status"
		data-testid="part-loading"
	>
		<ProtectedIcon icon="loading" class="size-4 animate-spin motion-reduce:animate-none" />
		{m.common_loading()}
	</p>
{/if}
