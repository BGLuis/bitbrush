// Web Worker CPU backend: the same Go/WASM core as ./cpu.ts, but on a
// worker thread so a slow filter (palette-mode dither ~100ms, a big source)
// never freezes scrolling or the sliders. This is the preferred backend;
// backend.ts falls back to the main-thread one if the worker can't start
// (no Worker constructor, WASM blocked in workers, strict CSP).

import { registerBackend, type FilterBackend } from "../backend";
import { packImages } from "../wasm";
import type {
  FilterParams,
  GifKeyframe,
  GifOptions,
  GradientParams,
  GradientCSSOptions,
  NoiseFieldParams,
  GeneratorParams,
  ComposeSpec,
  PaletteExtractOptions,
  PaletteHarmonyOptions,
  PipelineStage,
} from "../wasm";

interface Reply {
  id: number;
  ok: boolean;
  error?: string;
  text?: string;
  colors?: string[];
  buf?: ArrayBuffer;
  width?: number;
  height?: number;
}

const MAX_CACHE_BYTES = 16 * 1024 * 1024; // 16 MiB (~2048x2048 RGBA)
const MAX_EXTRAS_CACHE_BYTES = 32 * 1024 * 1024;

class WorkerBackend implements FilterBackend {
  readonly kind = "cpu-worker" as const;

  #worker: Worker | null = null;
  #seq = 1;
  #pending = new Map<number, { resolve: (r: Reply) => void; reject: (e: unknown) => void }>();

  // Cache source ImageData by object identity on the worker so slider drags
  // never re-slice or re-transfer unchanged RGBA buffers across postMessage.
  #imgIds = new WeakMap<ImageData, number>();
  #nextImgId = 1;
  #workerSrcId = 0;
  #workerComposeBaseId = 0;
  #workerComposeExtrasKey = "";

  #idFor(img: ImageData): number {
    let id = this.#imgIds.get(img);
    if (id === undefined) {
      id = this.#nextImgId++;
      this.#imgIds.set(img, id);
    }
    return id;
  }

  #clearCacheState(): void {
    this.#workerSrcId = 0;
    this.#workerComposeBaseId = 0;
    this.#workerComposeExtrasKey = "";
  }

  async init(): Promise<void> {
    if (typeof Worker === "undefined") {
      return Promise.reject(new Error("Web Workers unavailable"));
    }
    // Single warm Go/WASM worker: interactive streams and GIF renders each
    // execute as one WASM call, so spawning a second worker only doubles
    // startup WASM compile time and baseline Go heap memory.
    const worker = new Worker(new URL("../worker/filter-worker.ts", import.meta.url), {
      type: "classic",
    });
    worker.onmessage = (e: MessageEvent) => {
      const r = e.data as Reply;
      const waiter = this.#pending.get(r.id);
      if (!waiter) return;
      this.#pending.delete(r.id);
      r.ok ? waiter.resolve(r) : waiter.reject(new Error(r.error || "worker error"));
    };
    worker.onerror = (e) => {
      this.#clearCacheState();
      for (const [, w] of this.#pending) w.reject(new Error(e.message || "worker crashed"));
      this.#pending.clear();
    };
    this.#worker = worker;
    await this.#send({ op: "init" });
  }

  dispose(): void {
    this.#clearCacheState();
    if (this.#worker) {
      this.#worker.terminate();
      this.#worker = null;
    }
    for (const [, w] of this.#pending) w.reject(new Error("worker disposed"));
    this.#pending.clear();
  }

  #sendWithImage(op: string, img: ImageData, extra: Record<string, unknown>): Promise<Reply> {
    const imgId = this.#idFor(img);
    if (imgId === this.#workerSrcId) {
      return this.#send({ op, imgId, ...extra });
    }
    const copy = img.data.slice(); // don't neuter the caller's ImageData on transfer
    const cache = copy.byteLength <= MAX_CACHE_BYTES;
    if (cache) this.#workerSrcId = imgId;
    return this.#send(
      { op, imgId, cache, buf: copy.buffer, width: img.width, height: img.height, ...extra },
      [copy.buffer],
    );
  }

  async applyFilter(name: string, img: ImageData, params: FilterParams): Promise<ImageData> {
    const r = await this.#sendWithImage("filter", img, { name, params: JSON.stringify(params) });
    return new ImageData(new Uint8ClampedArray(r.buf!), r.width!, r.height!);
  }

  async applyPipeline(img: ImageData, chain: PipelineStage[]): Promise<ImageData> {
    const r = await this.#sendWithImage("pipeline", img, { chain: JSON.stringify(chain) });
    return new ImageData(new Uint8ClampedArray(r.buf!), r.width!, r.height!);
  }

  async asciiText(img: ImageData, params: FilterParams): Promise<string> {
    const r = await this.#sendWithImage("ascii", img, { params: JSON.stringify(params) });
    return r.text ?? "";
  }

  async renderGIF(
    name: string,
    img: ImageData,
    keyframes: GifKeyframe[],
    options: GifOptions,
  ): Promise<Uint8Array> {
    const r = await this.#sendWithImage("gif", img, {
      name,
      keyframes: JSON.stringify(keyframes),
      options: JSON.stringify(options),
    });
    return new Uint8Array(r.buf!);
  }

  async renderGradient(params: GradientParams): Promise<ImageData> {
    const r = await this.#send({
      op: "gradient",
      params: JSON.stringify(params),
      width: params.width,
      height: params.height,
    });
    return new ImageData(new Uint8ClampedArray(r.buf!), r.width!, r.height!);
  }

  async gradientCSS(params: GradientParams, options: GradientCSSOptions): Promise<string> {
    const r = await this.#send({
      op: "gradientCSS",
      params: JSON.stringify(params),
      options: JSON.stringify(options),
    });
    return r.text ?? "";
  }

  async renderNoiseField(params: NoiseFieldParams, w: number, h: number): Promise<ImageData> {
    const r = await this.#send({
      op: "noisefield",
      params: JSON.stringify(params),
      width: w,
      height: h,
    });
    return new ImageData(new Uint8ClampedArray(r.buf!), r.width!, r.height!);
  }

  async renderNoiseFieldGIF(
    start: NoiseFieldParams,
    end: NoiseFieldParams,
    w: number,
    h: number,
    options: GifOptions,
  ): Promise<Uint8Array> {
    const r = await this.#send({
      op: "noisefieldGif",
      startParams: JSON.stringify(start),
      endParams: JSON.stringify(end),
      width: w,
      height: h,
      options: JSON.stringify(options),
    });
    return new Uint8Array(r.buf!);
  }

  async renderGenerator(
    name: string,
    params: GeneratorParams,
    w: number,
    h: number,
  ): Promise<ImageData> {
    const r = await this.#send({
      op: "generator",
      name,
      params: JSON.stringify(params),
      width: w,
      height: h,
    });
    return new ImageData(new Uint8ClampedArray(r.buf!), r.width!, r.height!);
  }

  async renderComposite(
    base: ImageData | null,
    spec: ComposeSpec,
    extras: ImageData[],
  ): Promise<ImageData> {
    const transfer: Transferable[] = [];
    const msg: Record<string, unknown> = {
      op: "composite",
      spec: JSON.stringify(spec),
    };

    if (base === null) {
      msg.baseId = 0;
    } else {
      const baseId = this.#idFor(base);
      msg.baseId = baseId;
      if (baseId !== this.#workerComposeBaseId) {
        const baseCopy = base.data.slice(); // don't neuter caller's ImageData
        const baseCache = baseCopy.byteLength <= MAX_CACHE_BYTES;
        if (baseCache) this.#workerComposeBaseId = baseId;
        msg.base = baseCopy.buffer;
        msg.baseWidth = base.width;
        msg.baseHeight = base.height;
        msg.baseCache = baseCache;
        transfer.push(baseCopy.buffer);
      }
    }

    if (extras.length === 0) {
      msg.extrasKey = "";
    } else {
      const extrasKey = extras.map((im) => this.#idFor(im)).join(",");
      msg.extrasKey = extrasKey;
      if (extrasKey !== this.#workerComposeExtrasKey) {
        const { buf, dims } = packImages(extras);
        const extrasCache = buf.byteLength <= MAX_EXTRAS_CACHE_BYTES;
        if (extrasCache) this.#workerComposeExtrasKey = extrasKey;
        msg.extras = buf.buffer;
        msg.extrasByteLength = buf.byteLength;
        msg.dims = JSON.stringify(dims);
        msg.extrasCache = extrasCache;
        if (buf.byteLength) transfer.push(buf.buffer);
      }
    }

    const r = await this.#send(msg, transfer);
    return new ImageData(new Uint8ClampedArray(r.buf!), r.width!, r.height!);
  }

  async extractPalette(img: ImageData, options: PaletteExtractOptions): Promise<string[]> {
    const r = await this.#sendWithImage("extractPalette", img, { options: JSON.stringify(options) });
    return r.colors ?? [];
  }

  async genPalette(options: PaletteHarmonyOptions): Promise<string[]> {
    const r = await this.#send({ op: "genPalette", options: JSON.stringify(options) });
    return r.colors ?? [];
  }

  accelerates(): boolean {
    return true;
  }

  #send(msg: Record<string, unknown>, transfer: Transferable[] = []): Promise<Reply> {
    if (!this.#worker) return Promise.reject(new Error("no worker running"));
    const id = this.#seq++;
    return new Promise<Reply>((resolve, reject) => {
      this.#pending.set(id, { resolve, reject });
      this.#worker!.postMessage({ id, ...msg }, transfer);
    });
  }
}

registerBackend("cpu-worker", () => new WorkerBackend());
