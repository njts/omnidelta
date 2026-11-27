import { useEffect, useRef } from "react";

// The characters a flap shows while it turns: figures, and the delta.
const FLAPS = "0123456789Δ+:.#%";
// The cells a pointer pushes, how hard, and how they spring back.
const PUSH_RADIUS = 5;
const PUSH_FORCE = 30;
const SPRING = 0.025;
const DAMPING = 0.5;
// How often the lit flaps turn, and how many land on the yellow of a change, by default.
const TURN_MS = 70;
const CHANGED = 0.025;

interface Lit {
  col: number;
  row: number;
  char: string;
  changed: boolean;
  ox: number;
  oy: number;
  vx: number;
  vy: number;
}

const pick = () => FLAPS[Math.floor(Math.random() * FLAPS.length)] ?? "0";

/**
 * A word set in flaps: a grid of dark cells, and the word drawn in
 * characters that keep turning, like a departure board settling on a name.
 * A few land on the yellow, the colour of a change. The pointer pushes the
 * characters aside and they spring back. It holds still for people who ask
 * for less motion, and stops while it is out of sight.
 */
export function FlapField({
  word,
  className,
  at = 0.46,
  size: scale = 0.42,
  bare = false,
  turnMs = TURN_MS,
  changed: changedShare = CHANGED,
  settle = 0,
  idle = 0.002,
}: {
  word: string;
  className?: string;
  at?: number; // the word's middle, as a share of the height
  size?: number; // the word's type size, as a share of the height
  bare?: boolean; // no cells of its own: the band's pattern shows through
  turnMs?: number; // how often the flaps turn
  changed?: number; // the share of flaps that land on the yellow
  settle?: number; // after this many ms every flap stops but a few: 0 keeps them all turning
  idle?: number; // once settled, the share of flaps that still turn each time
}) {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = ref.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;
    const still = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    const css = getComputedStyle(canvas);
    const token = (name: string, fallback: string) => css.getPropertyValue(name).trim() || fallback;
    const gridColor = token("--color-frame-raised", "black");
    const charColor = token("--color-on-frame", "white");
    const accent = token("--color-accent", "yellow");
    const sans = token("--font-sans", "sans-serif");
    const mono = token("--font-mono", "monospace");

    let w = 0;
    let h = 0;
    let cell = 8;
    let step = 10;
    let lit: Lit[] = [];
    const grid = document.createElement("canvas"); // the dark cells, drawn once per size
    const mouse = { col: -999, row: -999, moving: false };
    let idle = 0;

    const setup = () => {
      const r = canvas.getBoundingClientRect();
      w = r.width;
      h = r.height;
      if (w === 0 || h === 0) return;
      const small = w < 768;
      cell = small ? 4 : 8;
      step = cell + (small ? 1 : 2);
      const cols = Math.floor(w / step);
      const rows = Math.floor(h / step);
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      canvas.width = Math.round(w * dpr);
      canvas.height = Math.round(h * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

      grid.width = canvas.width;
      grid.height = canvas.height;
      const g = grid.getContext("2d");
      if (!g) return;
      g.setTransform(dpr, 0, 0, dpr, 0, 0);
      g.clearRect(0, 0, w, h);
      if (!bare) {
        g.fillStyle = gridColor;
        for (let row = 0; row < rows; row++) {
          for (let col = 0; col < cols; col++) g.fillRect(col * step, row * step, cell, cell);
        }
      }

      // The word, drawn one pixel per cell and read back: a lit cell is a bright pixel.
      const s = document.createElement("canvas");
      s.width = cols;
      s.height = rows;
      const sc = s.getContext("2d", { willReadFrequently: true });
      if (!sc) return;
      sc.fillStyle = "black";
      sc.fillRect(0, 0, cols, rows);
      sc.fillStyle = "white";
      sc.textAlign = "center";
      sc.textBaseline = "middle";
      let size = rows * scale;
      sc.font = `600 ${size}px ${sans}`;
      size *= Math.min(1, (cols * 0.86) / Math.max(1, sc.measureText(word).width));
      sc.font = `600 ${size}px ${sans}`;
      sc.fillText(word, cols / 2, rows * at);
      const { data } = sc.getImageData(0, 0, cols, rows);
      lit = [];
      for (let row = 0; row < rows; row++) {
        for (let col = 0; col < cols; col++) {
          if ((data[(row * cols + col) * 4] ?? 0) / 255 > 0.5) {
            lit.push({ col, row, char: pick(), changed: Math.random() < changedShare, ox: 0, oy: 0, vx: 0, vy: 0 });
          }
        }
      }
    };

    const draw = () => {
      ctx.clearRect(0, 0, w, h);
      ctx.drawImage(grid, 0, 0, w, h);
      ctx.font = `${cell + 2}px ${mono}`;
      ctx.textAlign = "center";
      ctx.textBaseline = "top";
      for (const yellow of [false, true]) {
        ctx.fillStyle = yellow ? accent : charColor;
        for (const c of lit) {
          if (c.changed !== yellow) continue;
          ctx.fillText(c.char, (c.col + Math.round(c.ox)) * step + cell / 2, (c.row + Math.round(c.oy)) * step - 1);
        }
      }
    };

    // All the flaps turn at first; once settled, only a few, now and then.
    let since = 0;
    const turn = (t: number) => {
      if (!since) since = t;
      const settled = settle > 0 && t - since > settle;
      for (const c of lit) {
        if (settled && Math.random() >= idle) continue;
        c.char = pick();
        c.changed = Math.random() < changedShare;
      }
    };

    // One step of the push and the spring; true while anything is out of place.
    const physics = () => {
      let moving = false;
      for (const c of lit) {
        if (mouse.moving) {
          const dx = c.col + c.ox - mouse.col;
          const dy = c.row + c.oy - mouse.row;
          const d = Math.hypot(dx, dy);
          if (d > 0 && d < PUSH_RADIUS) {
            const f = (1 - d / PUSH_RADIUS) ** 2 * PUSH_FORCE;
            c.vx += (dx / d) * f;
            c.vy += (dy / d) * f;
          }
        }
        c.vx = (c.vx - c.ox * SPRING) * DAMPING;
        c.vy = (c.vy - c.oy * SPRING) * DAMPING;
        c.ox += c.vx;
        c.oy += c.vy;
        if (Math.abs(c.ox) < 0.01 && Math.abs(c.vx) < 0.01) c.ox = c.vx = 0;
        if (Math.abs(c.oy) < 0.01 && Math.abs(c.vy) < 0.01) c.oy = c.vy = 0;
        if (c.ox !== 0 || c.oy !== 0) moving = true;
      }
      return moving;
    };

    let raf = 0;
    let last = 0;
    const frame = (t: number) => {
      raf = requestAnimationFrame(frame);
      let changed = false;
      if (t - last > turnMs) {
        turn(t);
        last = t;
        changed = true;
      }
      if (physics()) changed = true;
      if (changed) draw();
    };
    const start = () => {
      if (!raf && !still) raf = requestAnimationFrame(frame);
    };
    const stop = () => {
      cancelAnimationFrame(raf);
      raf = 0;
    };

    const onMove = (e: PointerEvent) => {
      const r = canvas.getBoundingClientRect();
      mouse.col = (e.clientX - r.left) / step;
      mouse.row = (e.clientY - r.top) / step;
      mouse.moving = true;
      window.clearTimeout(idle);
      idle = window.setTimeout(() => (mouse.moving = false), 50);
    };
    const onLeave = () => {
      mouse.col = mouse.row = -999;
      mouse.moving = false;
    };

    let sized = 0;
    const resize = new ResizeObserver(() => {
      cancelAnimationFrame(sized);
      sized = requestAnimationFrame(() => {
        setup();
        draw();
      });
    });
    const seen = new IntersectionObserver(([e]) => (e?.isIntersecting ? start() : stop()));

    // The word is set in the page's own face, so it waits for the font.
    let gone = false;
    void document.fonts.ready.then(() => {
      if (gone) return;
      setup();
      draw();
      resize.observe(canvas);
      seen.observe(canvas);
      if (!still) {
        canvas.addEventListener("pointermove", onMove);
        canvas.addEventListener("pointerleave", onLeave);
      }
    });

    return () => {
      gone = true;
      stop();
      cancelAnimationFrame(sized);
      window.clearTimeout(idle);
      resize.disconnect();
      seen.disconnect();
      canvas.removeEventListener("pointermove", onMove);
      canvas.removeEventListener("pointerleave", onLeave);
    };
  }, [word, at, scale, bare, turnMs, changedShare, settle, idle]);

  return <canvas ref={ref} className={className} aria-hidden="true" />;
}
