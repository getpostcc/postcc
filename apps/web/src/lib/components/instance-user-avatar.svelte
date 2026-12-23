<script lang="ts">
	import * as Avatar from '@openpost/ui/components/avatar';
	import { personInitials } from '@openpost/ui/components/avatar/monogram.js';
	import type { components } from '#lib/api/types.js';

	let {
		user,
		class: className
	}: { user: components['schemas']['InstanceUserResponse']; class: string } = $props();
</script>

<Avatar.Root class={className}>
	{#if user.avatar_url}<Avatar.Image src={user.avatar_url} alt="" />{/if}
	<Avatar.Fallback>{personInitials(user.display_name.trim() || user.email)}</Avatar.Fallback>
</Avatar.Root>
