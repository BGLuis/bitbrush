<script lang="ts">
  import { untrack } from "svelte";
  import Topbar from "./Topbar.svelte";
  import ToolRail from "./ToolRail.svelte";
  import Stage from "./Stage.svelte";
  import Inspector from "./Inspector.svelte";
  import Statusbar from "./Statusbar.svelte";
  import DropZone from "./DropZone.svelte";
  import KeyboardShortcuts from "./KeyboardShortcuts.svelte";
  import Toast from "./Toast.svelte";
  import { ui, refs } from "./store.svelte";
  import { scheduleFilterRender } from "./lib/render";
  import { writeStateToURL } from "../state";
  import type { FilterParams } from "../wasm";
  import { generatorStore } from "./generator/generator-store.svelte";
  import { composeStore } from "./compose/compose-store.svelte";

  // The live filter loop: any change to effect / params / preview / engine
  // rewrites the URL recipe and asks render.ts for a (coalesced) repaint.
  // Generator and compose stores drive their own edits; wrap their entrypoints
  // in untrack() so this $effect only reacts to mode / image / engine changes
  // instead of subscribing to every internal field and double-rendering.
  $effect(() => {
    if (ui.mode === "filter") {
      untrack(() => generatorStore.stopAnimation());
      const name = ui.effectName;
      const params = $state.snapshot(ui.params) as FilterParams;
      const src = ui.preview;
      const pref = ui.settings.backend;

      writeStateToURL(name, params);

      const canvas = refs.canvas;
      if (!src || !canvas) return;
      scheduleFilterRender({ canvas, name, src, params, pref });
    } else if (ui.mode === "generator" || ui.mode === "pattern") {
      void ui.settings.backend;
      void ui.settings.previewMaxDim;
      untrack(() => {
        generatorStore.scheduleRender();
        generatorStore.syncAnimation();
      });
    } else if (ui.mode === "compose") {
      // Layer / slot / chain edits repaint via the store's own mutators;
      // this branch covers entering compose mode and a new base image or
      // engine change. Read those so the $effect re-runs on them.
      void ui.preview;
      void ui.original;
      void ui.settings.backend;
      untrack(() => {
        generatorStore.stopAnimation();
        composeStore.scheduleRender();
      });
    } else {
      untrack(() => generatorStore.stopAnimation());
    }
  });
</script>

<div class="shell">
  <Topbar />
  <main class="body">
    <ToolRail />
    <Stage />
    <Inspector />
  </main>
  <Statusbar />
</div>

<DropZone />
<KeyboardShortcuts />
<Toast />

<style>
  .shell {
    height: 100%;
    min-width: 960px;
    display: grid;
    grid-template-rows: 52px 1fr 30px;
    background: var(--bg);
  }
  .body {
    display: grid;
    grid-template-columns: 248px 1fr 320px;
    min-height: 0;
  }
</style>
