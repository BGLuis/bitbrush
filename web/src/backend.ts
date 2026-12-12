// The seam between the browser shell and whatever actually runs the pixel
// work. Every effect call in the app goes through a FilterBackend, so the
// engine underneath can change (main-thread WASM, a Web Worker, a WebGL2
// path) without the UI knowing.
//
// The interface is async on purpose: the Worker backend (the default once
// available) can only answer asynchronously, and a synchronous seam would
// have to be torn out to add it. GPU support is expressed as a per-effect
// capability check — a GPU backend delegates anything it can't accelerate
// to the CPU one rather than pretending to cover every effect.

import type {
  FilterParams,
  GifKeyframe,
  GifOptions,
  GradientParams,
  GradientCSSOptions,
  NoiseFieldParams,
  GeneratorParams,
  PaletteExtractOptions,
  PaletteHarmonyOptions,
  ComposeSpec,
  PipelineStage,
} from "./wasm";

export type BackendKind = "cpu" | "cpu-worker" | "gpu";
export type BackendPref = "auto" | "cpu" | "gpu";

export interface FilterBackend {
  readonly kind: BackendKind;
  /** Resolve once the engine is loaded and ready to take calls. */
  init(): Promise<void>;
  /** Whole-image filter. Returns fresh ImageData; never mutates the input. */
  applyFilter(name: string, img: ImageData, params: FilterParams): Promise<ImageData>;
  /** Apply an ordered chain of filter stages in one WASM call. */
  applyPipeline(img: ImageData, chain: PipelineStage[]): Promise<ImageData>;
  /** ASCII filter's text export. */
  asciiText(img: ImageData, params: FilterParams): Promise<string>;
  /**
   * Render an animated GIF by interpolating params between keyframes. Runs
   * on the CPU core regardless of backend (multi-frame, GPU-unfriendly), so
   * every backend implements it the same way.
   */
  renderGIF(
    name: string,
    img: ImageData,
    keyframes: GifKeyframe[],
    options: GifOptions,
  ): Promise<Uint8Array>;
  /** Render a multi-stop gradient (internal/gradient). */
  renderGradient(params: GradientParams): Promise<ImageData>;
  /** Emit the CSS string for a gradient. */
  gradientCSS(params: GradientParams, options: GradientCSSOptions): Promise<string>;
  /** Render a generative noise-field gradient (internal/noisefield). */
  renderNoiseField(params: NoiseFieldParams, w: number, h: number): Promise<ImageData>;
  /** Direct GPU zero-copy blit to target canvas without gl.readPixels. */
  renderNoiseFieldToCanvas?(
    targetCanvas: HTMLCanvasElement,
    params: NoiseFieldParams,
    w: number,
    h: number,
  ): void;
  /** Render an animated GIF from noise-field gradient params (internal/anim). */
  renderNoiseFieldGIF(
    start: NoiseFieldParams,
    end: NoiseFieldParams,
    w: number,
    h: number,
    options: GifOptions,
  ): Promise<Uint8Array>;
  /** Render a named algorithmic generator (internal/generators registry). */
  renderGenerator(name: string, params: GeneratorParams, w: number, h: number): Promise<ImageData>;
  /**
   * Composite an ordered layer stack (internal/compositor, "Compor" mode).
   * base is the primary image or null; extras[i] backs the i-th image layer.
   * Runs on the CPU core — one boundary crossing per render.
   */
  renderComposite(
    base: ImageData | null,
    spec: ComposeSpec,
    extras: ImageData[],
  ): Promise<ImageData>;
  /** Extract a palette from an image (internal/palette). */
  extractPalette(img: ImageData, options: PaletteExtractOptions): Promise<string[]>;
  /** Generate a harmony palette from a base colour. */
  genPalette(options: PaletteHarmonyOptions): Promise<string[]>;
  /**
   * True when this backend runs `name` on its own fast path. A GPU backend
   * returns false for effects it hasn't got a shader for (the caller then
   * uses the CPU backend for those); CPU backends accelerate everything, so
   * they always return true.
   */
  accelerates(name: string): boolean;
  /** Optional teardown hook invoked by resetBackend(). */
  dispose?(): void;
}

// Cache instantiated backends by resolved BackendKind so overlapping prefs
// (e.g. "auto" and "cpu" both resolving to "cpu-worker") share one instance
// instead of spawning duplicate Worker / Go-WASM runtimes.
const byKind = new Map<BackendKind, Promise<FilterBackend>>();
const byPref = new Map<BackendPref, Promise<FilterBackend>>();

// Registered by whichever module owns each implementation, so backend.ts
// doesn't import the Worker or WebGL code (and their bundles) unless asked.
// Factories may be async (e.g. dynamic import()) so non-default backends stay
// out of the initial JS bundle until requested.
type Factory = () => FilterBackend | Promise<FilterBackend>;
const factories: Partial<Record<BackendKind, Factory>> = {};

export function registerBackend(kind: BackendKind, make: Factory): void {
  factories[kind] = make;
}

function getOrCreateKind(kind: BackendKind): Promise<FilterBackend> {
  const existing = byKind.get(kind);
  if (existing) return existing;

  const make = factories[kind];
  if (!make) return Promise.reject(new Error(`backend "${kind}" not registered`));

  const p = (async () => {
    const backend = await make();
    await backend.init();
    return backend;
  })().catch((err) => {
    // Allow retries / fallbacks if init failed.
    if (byKind.get(kind) === p) byKind.delete(kind);
    throw err;
  });

  byKind.set(kind, p);
  return p;
}

/**
 * Resolve the backend for a preference, reusing the cached backend per kind.
 * "auto" prefers the Worker (no main-thread jank), then GPU, then main-thread CPU;
 * "cpu" forces a CPU path (Worker if present); "gpu" forces GPU and throws if it isn't available.
 * Candidates are tried in order and the first whose init() succeeds wins.
 */
export function getBackend(pref: BackendPref = "auto"): Promise<FilterBackend> {
  const cached = byPref.get(pref);
  if (cached) return cached;

  const p = (async () => {
    const errors: unknown[] = [];
    for (const kind of candidateKinds(pref)) {
      try {
        return await getOrCreateKind(kind);
      } catch (err) {
        errors.push(err);
      }
    }
    throw new AggregateError(errors, `no usable backend for preference "${pref}"`);
  })().catch((err) => {
    if (byPref.get(pref) === p) byPref.delete(pref);
    throw err;
  });

  byPref.set(pref, p);
  return p;
}

function candidateKinds(pref: BackendPref): BackendKind[] {
  if (!factories.cpu) throw new Error("no CPU backend registered");

  if (pref === "gpu") {
    if (!factories.gpu) throw new Error("GPU backend unavailable");
    return factories["cpu-worker"] ? ["gpu", "cpu-worker", "cpu"] : ["gpu", "cpu"];
  }
  if (pref === "cpu") {
    return factories["cpu-worker"] ? ["cpu-worker", "cpu"] : ["cpu"];
  }
  // auto: Worker first (no jank, covers everything), then GPU, then main thread
  const order: BackendKind[] = ["cpu-worker", "gpu", "cpu"];
  return order.filter((k) => Boolean(factories[k]));
}

/** Drop the cached backends so the next getBackend() rebuilds them. */
export function resetBackend(): void {
  for (const p of byKind.values()) {
    void p.then((b) => b.dispose?.()).catch(() => undefined);
  }
  byKind.clear();
  byPref.clear();
}
