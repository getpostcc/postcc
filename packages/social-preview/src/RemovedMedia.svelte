<script lang="ts">
  import { previewLabels } from "./labels";
  const labels = previewLabels();
</script>

<!-- The file is gone here. The network keeps its own copy, so the post still has it. -->
<div class="removed-media"><p>{labels().removedMedia}</p></div>

<style>
  .removed-media {
    display: grid;
    width: 100%;
    height: 100%;
    min-height: 7rem;
    place-items: center;
    background: #232326;
    color: #e4e4e7;
    padding: 1rem;
  }

  p {
    max-width: 26ch;
    margin: 0;
    font-size: 0.82rem;
    line-height: 1.5;
    text-align: center;
    text-wrap: balance;
    overflow-wrap: anywhere;
  }
</style>
