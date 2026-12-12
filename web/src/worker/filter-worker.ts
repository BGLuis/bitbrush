// @ts-nocheck
// Classic Web Worker that owns a second Go/WASM instance, so pixel work
// never blocks the page. Deliberately a plain classic script (no ESM
// import/export) so it can `importScripts('/wasm_exec.js')` — the same Go
// runtime the page loads — and call the bitbrush* globals it registers.
//
// This is the one untyped file on the web side, by the same logic as
// cmd/wasm/main.go on the Go side: it's a thin message router across a
// boundary, and its contract is enforced from the typed WorkerBackend in
// ../backends/worker.ts. Protocol: one request -> one reply keyed by `id`,
// RGBA / GIF buffers transferred (not copied) over postMessage.

importScripts(new URL("/wasm_exec.js", self.location.origin).href);

let wasmReady = null;
function ensureWasm() {
  if (!wasmReady) {
    wasmReady = (async () => {
      const go = new Go();
      const { instance } = await WebAssembly.instantiateStreaming(fetch("/main.wasm"), go.importObject);
      void go.run(instance); // resolves only when the module exits
    })();
  }
  return wasmReady;
}

// Single-slot caches for interactive previews so slider drags don't re-slice
// and re-transfer unchanged source RGBA buffers from the main thread.
let cachedSrc = null;
let cachedComposeBase = null;
let cachedComposeExtras = null;

self.onmessage = async (e) => {
  const req = e.data;
  try {
    await ensureWasm();

    if (req.op === "init") {
      self.postMessage({ id: req.id, ok: true });
      return;
    }

    // r.data is a fresh JS-heap Uint8Array (Go's uint8Array.New + CopyBytesToJS),
    // not a view onto WASM memory, so its buffer can be transferred as-is —
    // no defensive .slice() copy.

    // Ops with no input buffer.
    if (req.op === "gradient") {
      const r = bitbrushRenderGradient(req.params);
      if (!r.ok || !r.data) throw new Error(r.error || "gradient render failed");
      self.postMessage({ id: req.id, ok: true, buf: r.data.buffer, width: req.width, height: req.height }, [r.data.buffer]);
      return;
    }
    if (req.op === "noisefield") {
      const r = bitbrushRenderNoiseField(req.params, req.width, req.height);
      if (!r.ok || !r.data) throw new Error(r.error || "noise field render failed");
      self.postMessage({ id: req.id, ok: true, buf: r.data.buffer, width: req.width, height: req.height }, [r.data.buffer]);
      return;
    }
    if (req.op === "noisefieldGif") {
      const r = bitbrushRenderNoiseFieldGIF(req.startParams, req.endParams, req.width, req.height, req.options);
      if (!r.ok || !r.data) throw new Error(r.error || "noise field gif failed");
      self.postMessage({ id: req.id, ok: true, buf: r.data.buffer }, [r.data.buffer]);
      return;
    }
    if (req.op === "generator") {
      const r = bitbrushRenderGenerator(req.name, req.params, req.width, req.height);
      if (!r.ok || !r.data) throw new Error(r.error || "generator render failed");
      self.postMessage({ id: req.id, ok: true, buf: r.data.buffer, width: req.width, height: req.height }, [r.data.buffer]);
      return;
    }
    if (req.op === "composite") {
      let base = null;
      let baseWidth = 0;
      let baseHeight = 0;
      if (req.base) {
        base = new Uint8Array(req.base);
        baseWidth = req.baseWidth;
        baseHeight = req.baseHeight;
        if (req.baseCache) {
          cachedComposeBase = { id: req.baseId, bytes: base, width: baseWidth, height: baseHeight };
        }
      } else if (req.baseId) {
        if (!cachedComposeBase || cachedComposeBase.id !== req.baseId) {
          throw new Error("missing cached compose base image");
        }
        base = cachedComposeBase.bytes;
        baseWidth = cachedComposeBase.width;
        baseHeight = cachedComposeBase.height;
      }

      let extras = new Uint8Array(0);
      let dims = "[]";
      if (req.extras) {
        extras = req.extrasByteLength ? new Uint8Array(req.extras, 0, req.extrasByteLength) : new Uint8Array(0);
        dims = req.dims;
        if (req.extrasCache) {
          cachedComposeExtras = { key: req.extrasKey, bytes: extras, dims };
        }
      } else if (req.extrasKey) {
        if (!cachedComposeExtras || cachedComposeExtras.key !== req.extrasKey) {
          throw new Error("missing cached compose extra images");
        }
        extras = cachedComposeExtras.bytes;
        dims = cachedComposeExtras.dims;
      }

      const r = bitbrushRenderComposite(base, baseWidth, baseHeight, req.spec, extras, dims);
      if (!r.ok || !r.data) throw new Error(r.error || "composite failed");
      self.postMessage({ id: req.id, ok: true, buf: r.data.buffer, width: r.width, height: r.height }, [r.data.buffer]);
      return;
    }
    if (req.op === "gradientCSS") {
      const r = bitbrushGradientCSS(req.params, req.options);
      if (!r.ok) throw new Error(r.error || "gradient css failed");
      self.postMessage({ id: req.id, ok: true, text: r.css });
      return;
    }
    if (req.op === "genPalette") {
      const r = bitbrushGenPalette(req.options);
      if (!r.ok) throw new Error(r.error || "palette generate failed");
      self.postMessage({ id: req.id, ok: true, colors: r.colors });
      return;
    }

    let bytes;
    let width;
    let height;
    if (req.buf) {
      bytes = new Uint8Array(req.buf);
      width = req.width;
      height = req.height;
      if (req.cache) {
        cachedSrc = { id: req.imgId, bytes, width, height };
      }
    } else {
      if (!cachedSrc || cachedSrc.id !== req.imgId) {
        throw new Error("missing cached source image");
      }
      bytes = cachedSrc.bytes;
      width = cachedSrc.width;
      height = cachedSrc.height;
    }

    if (req.op === "extractPalette") {
      const r = bitbrushExtractPalette(bytes, width, height, req.options);
      if (!r.ok) throw new Error(r.error || "palette extract failed");
      self.postMessage({ id: req.id, ok: true, colors: r.colors });
      return;
    }

    if (req.op === "ascii") {
      const r = bitbrushAsciiText(bytes, width, height, req.params);
      if (!r.ok) throw new Error(r.error || "ascii text failed");
      self.postMessage({ id: req.id, ok: true, text: r.text });
      return;
    }

    if (req.op === "gif") {
      const r = bitbrushRenderGIF(req.name, bytes, width, height, req.keyframes, req.options);
      if (!r.ok || !r.data) throw new Error(r.error || "gif render failed");
      self.postMessage({ id: req.id, ok: true, buf: r.data.buffer }, [r.data.buffer]);
      return;
    }

    if (req.op === "pipeline") {
      const r = bitbrushApplyPipeline(bytes, width, height, req.chain);
      if (!r.ok || !r.data) throw new Error(r.error || "pipeline failed");
      self.postMessage(
        { id: req.id, ok: true, buf: r.data.buffer, width, height },
        [r.data.buffer],
      );
      return;
    }

    const r = bitbrushApplyFilter(req.name, bytes, width, height, req.params);
    if (!r.ok || !r.data) throw new Error(r.error || "filter failed");
    self.postMessage(
      { id: req.id, ok: true, buf: r.data.buffer, width, height },
      [r.data.buffer],
    );
  } catch (err) {
    self.postMessage({ id: req.id, ok: false, error: String(err) });
  }
};
