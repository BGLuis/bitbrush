// Shared app state for the Estúdio shell, as Svelte 5 runes. Components import
// `ui` and read/mutate it directly instead of prop-drilling through the shell.
//
// Framework-agnostic modules (backend, state URL codec, settings, wasm, the
// effect descriptors) stay where they are — this only wires them to the UI.

import { effects, type EffectUI } from "../ui/controls";
import { readStateFromURL, onURLCommit } from "../state";
import { readSettings, type Settings } from "../settings";
import type { FilterParams } from "../wasm";
import { generatorStore } from "./generator/generator-store.svelte";
import { composeStore } from "./compose/compose-store.svelte";

export type Mode = "filter" | "pattern" | "generator" | "palette" | "compose";

export function effectByName(name: string): EffectUI | undefined {
  return effects.find((e) => e.name === name);
}

/** Build a params object from an effect's descriptors, optionally seeded from
 *  values carried in on a shared link. Reset always targets these defaults. */
export function defaultParams(name: string, seed?: FilterParams): FilterParams {
  const eff = effectByName(name);
  const out: FilterParams = {};
  if (!eff) return out;
  for (const c of eff.controls) {
    out[c.key] = seed && c.key in seed ? seed[c.key]! : c.default;
  }
  return out;
}

const url = readStateFromURL();
const startMode = url.mode ?? "filter";
const startEffect = url.effect && effectByName(url.effect) ? url.effect : effects[0].name;

if (url.generator) {
  generatorStore.hydrateFromURL(url.generator);
}
if (url.compose) {
  composeStore.hydrateFromURL(url.compose);
}

class AppUI {
  mode = $state<Mode>(startMode as Mode);
  effectName = $state<string>(startEffect);
  params = $state<FilterParams>(defaultParams(startEffect, url.effect ? url.params : undefined));
  // Binary ImageData payloads use $state.raw so Svelte never wraps pixel
  // buffers in deep reactive proxies.
  original = $state.raw<ImageData | null>(null);
  preview = $state.raw<ImageData | null>(null);
  settings = $state<Settings>(readSettings());
  /** Live query string, refreshed whenever the recipe is committed to the URL. */
  query = $state<string>(location.search);
}

export const ui = new AppUI();

onURLCommit((search) => {
  ui.query = search;
});

/** DOM handles a few parts need but that aren't reactive state. */
export const refs: { canvas: HTMLCanvasElement | null } = { canvas: null };

export function selectEffect(name: string): void {
  ui.mode = "filter";
  ui.effectName = name;
  // Switching effects starts from that effect's own defaults.
  ui.params = defaultParams(name);
}

export function selectPatternTool(name: string): void {
  ui.mode = "pattern";
  generatorStore.generatorMode = "patterns";
  generatorStore.selectPattern(name);
}

export function selectGenerator(mode: "generator" | "palette"): void {
  ui.mode = mode;
  if (mode === "generator") {
    if (generatorStore.generatorMode === "patterns") {
      generatorStore.generatorMode = "noise";
    }
    generatorStore.scheduleRender();
    generatorStore.syncAnimation();
  } else {
    generatorStore.stopAnimation();
  }
}

export function selectCompose(): void {
  ui.mode = "compose";
  generatorStore.stopAnimation();
  composeStore.scheduleRender();
}

export function resetParams(): void {
  ui.params = defaultParams(ui.effectName);
}
