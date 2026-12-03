"use client";
// Image editor for question and answer images: zoom (slider, wheel, pinch), rotation (90° steps + fine
// straightening), crop with a free frame or a fixed format (1:1, 4:3, 3:2, 16:9 – portrait/landscape switch).
// The result is rendered client-side (long side ≤ OUT_MAX) and handed back as a JPEG file for the regular upload,
// together with the unedited original and the editor state – the server keeps both next to the image, so "Bearbeiten"
// always starts again from the original with the previous crop (POST /api/uploads original+edit, GET …/source).
// The stage works in fixed logical coordinates (STAGE_W × STAGE_H), so a saved state fits any screen size.
// useImageEditor(): edit(file) / editKey(key) open the dialog and resolve with the result (null = cancelled).
import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { useTranslations } from "next-intl";
import {
  Alert, Box, Button, CircularProgress, DialogActions, DialogContent, DialogTitle, IconButton, Slider, Stack, ToggleButton,
  ToggleButtonGroup, Tooltip, Typography, useMediaQuery, useTheme,
} from "@mui/material";
import ZoomInRoundedIcon from "@mui/icons-material/ZoomInRounded";
import ZoomOutRoundedIcon from "@mui/icons-material/ZoomOutRounded";
import RotateLeftRoundedIcon from "@mui/icons-material/RotateLeftRounded";
import RotateRightRoundedIcon from "@mui/icons-material/RotateRightRounded";
import StraightenRoundedIcon from "@mui/icons-material/StraightenRounded";
import CropPortraitRoundedIcon from "@mui/icons-material/CropPortraitRounded";
import CropLandscapeRoundedIcon from "@mui/icons-material/CropLandscapeRounded";
import RestartAltRoundedIcon from "@mui/icons-material/RestartAltRounded";
import GuardedDialog from "@/components/GuardedDialog";
import { withTenant } from "@/lib/api";
import { mediaUrl } from "@/lib/hooks";

/** Long side of the rendered result (the server scales question images down further). */
const OUT_MAX = 2000;
const MAX_ZOOM = 8;
/** Logical stage size (the canvas is scaled to the dialog width). */
const STAGE_W = 600;
const STAGE_H = 440;
/** Long side of the kept original. */
const ORIGINAL_MAX = 2000;
/** Free space around the image in the stage (stage pixels). */
const MARGIN = 16;
/** Smallest crop frame (stage pixels). */
const MIN_CROP = 32;
/** Grab distance of the frame's corners/edges (stage pixels). */
const GRAB = 16;

export type Ratio = "free" | "1:1" | "4:3" | "3:2" | "16:9";
const RATIOS: Ratio[] = ["free", "1:1", "4:3", "3:2", "16:9"];
type Orient = "landscape" | "portrait";

interface Rect { x: number; y: number; w: number; h: number }
interface View { rot: number; fine: number; zoom: number; x: number; y: number } // x/y: image center offset from the stage center

/** Editor state kept with an edited image (logical stage coordinates). */
export interface ImageEditState { v: 1; view: View; crop: Rect; ratio: Ratio; orient: Orient }
/** What the editor hands back: the edited image, the unedited original (normalized) and the state. */
export interface ImageEditResult { file: File; original: File; edit: ImageEditState }
export interface ImageEditOptions {
  /** Fixed format (e.g. "1:1" for answer tiles): no format choice. */
  ratio?: Exclude<Ratio, "free">;
  /** Restore a previous edit of this original. */
  state?: ImageEditState | null;
}

/** Width/height of the format (null = free). */
function ratioValue(r: Ratio, o: Orient): number | null {
  if (r === "free") return null;
  const [a, b] = r.split(":").map(Number);
  const long = Math.max(a, b) / Math.min(a, b);
  return o === "landscape" ? long : 1 / long;
}

/** Image size after the 90° steps. */
const dims = (img: HTMLImageElement, rot: number) =>
  rot % 180 !== 0 ? { w: img.naturalHeight, h: img.naturalWidth } : { w: img.naturalWidth, h: img.naturalHeight };

/** Stage pixels per image pixel. */
function scaleOf(img: HTMLImageElement, v: View, W: number, H: number) {
  const { w, h } = dims(img, v.rot);
  return Math.min((W - 2 * MARGIN) / w, (H - 2 * MARGIN) / h) * v.zoom;
}

/** Draws the image in stage coordinates (the caller sets up any further transform). */
function paint(ctx: CanvasRenderingContext2D, img: HTMLImageElement, v: View, W: number, H: number) {
  const s = scaleOf(img, v, W, H);
  ctx.save();
  ctx.translate(W / 2 + v.x, H / 2 + v.y);
  ctx.rotate(((v.rot + v.fine) * Math.PI) / 180);
  ctx.scale(s, s);
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(img, -img.naturalWidth / 2, -img.naturalHeight / 2);
  ctx.restore();
}

/** Bounding box of the displayed image (90° steps only), clipped to the stage. */
function imageBox(img: HTMLImageElement, v: View, W: number, H: number): Rect {
  const s = scaleOf(img, v, W, H);
  const { w, h } = dims(img, v.rot);
  const x0 = Math.max(0, W / 2 + v.x - (w * s) / 2), y0 = Math.max(0, H / 2 + v.y - (h * s) / 2);
  const x1 = Math.min(W, W / 2 + v.x + (w * s) / 2), y1 = Math.min(H, H / 2 + v.y + (h * s) / 2);
  return { x: x0, y: y0, w: Math.max(MIN_CROP, x1 - x0), h: Math.max(MIN_CROP, y1 - y0) };
}

/** Largest centered frame of the ratio inside the image box (free: the image box itself). */
function fitFrame(box: Rect, ratio: number | null): Rect {
  if (ratio == null) return box;
  let w = box.w, h = w / ratio;
  if (h > box.h) { h = box.h; w = h * ratio; }
  return { x: box.x + (box.w - w) / 2, y: box.y + (box.h - h) / 2, w, h };
}

/** Keeps the frame inside the stage (moving it, shrinking only when it is larger than the stage). */
function clampMove(r: Rect, W: number, H: number): Rect {
  const w = Math.min(r.w, W), h = Math.min(r.h, H);
  return { w, h, x: Math.min(W - w, Math.max(0, r.x)), y: Math.min(H - h, Math.max(0, r.y)) };
}

type Drag =
  | { mode: "pan"; sx: number; sy: number; v: View }
  | { mode: "move"; sx: number; sy: number; r: Rect }
  | { mode: "resize"; hx: -1 | 0 | 1; hy: -1 | 0 | 1; r: Rect };

/** Which part of the frame is under the pointer: corner/edge handle, inside, or nothing. */
function hit(r: Rect, x: number, y: number, fixed: boolean): { hx: -1 | 0 | 1; hy: -1 | 0 | 1 } | "inside" | null {
  const near = (a: number, b: number) => Math.abs(a - b) <= GRAB;
  const inX = x >= r.x - GRAB && x <= r.x + r.w + GRAB, inY = y >= r.y - GRAB && y <= r.y + r.h + GRAB;
  if (!inX || !inY) return null;
  const hx = near(x, r.x) ? -1 : near(x, r.x + r.w) ? 1 : 0;
  const hy = near(y, r.y) ? -1 : near(y, r.y + r.h) ? 1 : 0;
  if (hx && hy) return { hx, hy };
  if (!fixed && (hx || hy)) return { hx, hy }; // edges only for the free frame
  return x > r.x && x < r.x + r.w && y > r.y && y < r.y + r.h ? "inside" : null;
}

/** New frame while dragging a handle: the opposite side/corner stays; fixed formats keep their ratio. */
function resize(d: Extract<Drag, { mode: "resize" }>, x: number, y: number, ratio: number | null, W: number, H: number): Rect {
  const r = d.r;
  let x0 = r.x, y0 = r.y, x1 = r.x + r.w, y1 = r.y + r.h;
  if (d.hx === -1) x0 = Math.min(x1 - MIN_CROP, Math.max(0, x));
  if (d.hx === 1) x1 = Math.max(x0 + MIN_CROP, Math.min(W, x));
  if (d.hy === -1) y0 = Math.min(y1 - MIN_CROP, Math.max(0, y));
  if (d.hy === 1) y1 = Math.max(y0 + MIN_CROP, Math.min(H, y));
  if (ratio == null) return { x: x0, y: y0, w: x1 - x0, h: y1 - y0 };
  // corner with a fixed ratio: the larger side wins, then fit into the stage from the anchor corner
  const ax = d.hx === -1 ? r.x + r.w : r.x, ay = d.hy === -1 ? r.y + r.h : r.y;
  let w = x1 - x0, h = y1 - y0;
  if (w / h > ratio) h = w / ratio; else w = h * ratio;
  const maxW = d.hx === -1 ? ax : W - ax, maxH = d.hy === -1 ? ay : H - ay;
  const k = Math.min(1, maxW / w, maxH / h);
  w *= k; h *= k;
  if (w < MIN_CROP || h < MIN_CROP) { const g = Math.max(MIN_CROP / w, MIN_CROP / h); w *= g; h *= g; }
  return { x: d.hx === -1 ? ax - w : ax, y: d.hy === -1 ? ay - h : ay, w, h };
}

/** Renders the frame's content at image resolution (long side ≤ OUT_MAX) as a JPEG file. */
async function render(img: HTMLImageElement, v: View, crop: Rect, W: number, H: number, name: string): Promise<File> {
  let f = 1 / scaleOf(img, v, W, H); // image pixels per stage pixel
  f = Math.min(f, OUT_MAX / Math.max(crop.w, crop.h));
  const cw = Math.max(1, Math.round(crop.w * f)), ch = Math.max(1, Math.round(crop.h * f));
  const c = document.createElement("canvas");
  c.width = cw;
  c.height = ch;
  const ctx = c.getContext("2d")!;
  ctx.fillStyle = "#fff"; // outside the image (zoomed out / straightened): white like the server's JPEG
  ctx.fillRect(0, 0, cw, ch);
  ctx.scale(cw / crop.w, ch / crop.h);
  ctx.translate(-crop.x, -crop.y);
  paint(ctx, img, v, W, H);
  const blob = await new Promise<Blob | null>((res) => c.toBlob(res, "image/jpeg", 0.92));
  if (!blob) throw new Error("render failed");
  return new File([blob], name.replace(/\.[^.]*$/, "") + ".jpg", { type: "image/jpeg" });
}

const START: View = { rot: 0, fine: 0, zoom: 1, x: 0, y: 0 };

/** The original as a normalized JPEG (long side ≤ ORIGINAL_MAX, orientation applied by the browser, no metadata). */
async function normalizeOriginal(img: HTMLImageElement, name: string): Promise<File> {
  const k = Math.min(1, ORIGINAL_MAX / Math.max(img.naturalWidth, img.naturalHeight));
  const c = document.createElement("canvas");
  c.width = Math.max(1, Math.round(img.naturalWidth * k));
  c.height = Math.max(1, Math.round(img.naturalHeight * k));
  const ctx = c.getContext("2d")!;
  ctx.fillStyle = "#fff";
  ctx.fillRect(0, 0, c.width, c.height);
  ctx.drawImage(img, 0, 0, c.width, c.height);
  const blob = await new Promise<Blob | null>((res) => c.toBlob(res, "image/jpeg", 0.92));
  if (!blob) throw new Error("render failed");
  return new File([blob], name.replace(/\.[^.]*$/, "") + ".orig.jpg", { type: "image/jpeg" });
}

function ImageEditorDialog({ file, opts, onDone }: { file: File | null; opts: ImageEditOptions; onDone: (r: ImageEditResult | null) => void }) {
  const t = useTranslations("imageEditor");
  const theme = useTheme();
  const small = useMediaQuery(theme.breakpoints.down("sm"));
  const fixed = opts.ratio ?? null;
  const [img, setImg] = useState<HTMLImageElement | null>(null);
  const [failed, setFailed] = useState(false);
  const [view, setView] = useState<View>(START);
  const [ratio, setRatio] = useState<Ratio>("free");
  const [orient, setOrient] = useState<Orient>("landscape");
  const [crop, setCrop] = useState<Rect>({ x: 0, y: 0, w: 0, h: 0 });
  const [dispW, setDispW] = useState(0); // displayed stage width (CSS pixels)
  const size = { W: STAGE_W, H: STAGE_H };
  const scale = dispW / STAGE_W; // CSS pixels per stage unit
  const [changed, setChanged] = useState(false);
  const [busy, setBusy] = useState(false);
  const canvas = useRef<HTMLCanvasElement | null>(null);
  const stage = useRef<HTMLDivElement | null>(null);
  const drag = useRef<Drag | null>(null);
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const pinch = useRef<{ d: number; v: View } | null>(null);
  const rv = ratioValue(ratio, orient);

  // load the file (a saved state restores the previous edit, a fixed format starts with it)
  useEffect(() => {
    setImg(null); setFailed(false); setChanged(false); setBusy(false);
    const st = opts.state;
    setView(st?.view ?? START);
    setRatio(fixed ?? st?.ratio ?? "free");
    setOrient(st?.orient ?? "landscape");
    if (!file) return;
    const url = URL.createObjectURL(file);
    const i = new Image();
    i.onload = () => {
      if (st) {
        setCrop(st.crop);
      } else {
        const o: Orient = i.naturalHeight > i.naturalWidth ? "portrait" : "landscape";
        setOrient(o);
        setCrop(fitFrame(imageBox(i, START, STAGE_W, STAGE_H), ratioValue(fixed ?? "free", o)));
      }
      setImg(i);
    };
    i.onerror = () => setFailed(true);
    i.src = url;
    return () => URL.revokeObjectURL(url);
  }, [file]); // eslint-disable-line react-hooks/exhaustive-deps

  // the stage is scaled to the dialog width
  const observer = useRef<ResizeObserver | null>(null);
  const measure = useCallback((el: HTMLDivElement | null) => {
    observer.current?.disconnect();
    observer.current = null;
    stage.current = el;
    if (!el) return;
    observer.current = new ResizeObserver(() => setDispW(Math.round(el.clientWidth)));
    observer.current.observe(el);
  }, []);

  // initial frame (and after the 90° rotation / format change): fit into the image
  const refit = (v: View, r: Ratio, o: Orient) => {
    if (img) setCrop(fitFrame(imageBox(img, v, STAGE_W, STAGE_H), ratioValue(r, o)));
  };

  // paint the stage
  useEffect(() => {
    const c = canvas.current;
    if (!c || !img || !dispW) return;
    const dpr = window.devicePixelRatio || 1;
    c.width = Math.round(dispW * dpr);
    c.height = Math.round(dispW * (STAGE_H / STAGE_W) * dpr);
    const ctx = c.getContext("2d")!;
    const k = (dispW * dpr) / STAGE_W;
    ctx.setTransform(k, 0, 0, k, 0, 0);
    ctx.fillStyle = "#1e1e1e";
    ctx.fillRect(0, 0, size.W, size.H);
    paint(ctx, img, view, size.W, size.H);
    // darken outside the frame
    ctx.fillStyle = "rgba(0,0,0,0.55)";
    ctx.beginPath();
    ctx.rect(0, 0, size.W, size.H);
    ctx.rect(crop.x, crop.y, crop.w, crop.h);
    ctx.fill("evenodd");
    // frame, rule of thirds, corner handles
    ctx.strokeStyle = "rgba(255,255,255,0.45)";
    ctx.lineWidth = 1;
    ctx.beginPath();
    for (const k of [1, 2]) {
      ctx.moveTo(crop.x + (crop.w * k) / 3, crop.y); ctx.lineTo(crop.x + (crop.w * k) / 3, crop.y + crop.h);
      ctx.moveTo(crop.x, crop.y + (crop.h * k) / 3); ctx.lineTo(crop.x + crop.w, crop.y + (crop.h * k) / 3);
    }
    ctx.stroke();
    ctx.strokeStyle = "#fff";
    ctx.lineWidth = 2;
    ctx.strokeRect(crop.x, crop.y, crop.w, crop.h);
    ctx.lineWidth = 4;
    const L = Math.min(18, crop.w / 3, crop.h / 3);
    for (const [cx, cy, dx, dy] of [[crop.x, crop.y, 1, 1], [crop.x + crop.w, crop.y, -1, 1], [crop.x, crop.y + crop.h, 1, -1], [crop.x + crop.w, crop.y + crop.h, -1, -1]]) {
      ctx.beginPath();
      ctx.moveTo(cx + dx * L, cy); ctx.lineTo(cx, cy); ctx.lineTo(cx, cy + dy * L);
      ctx.stroke();
    }
  }, [img, view, crop, dispW]); // eslint-disable-line react-hooks/exhaustive-deps

  const change = (v: View) => { setView(v); setChanged(true); };
  /** Zoom around the stage center (the image point in the middle stays). */
  const zoomTo = (from: View, z: number) => {
    const zoom = Math.min(MAX_ZOOM, Math.max(1, z));
    const k = zoom / from.zoom;
    change({ ...from, zoom, x: from.x * k, y: from.y * k });
  };
  const rotate = (d: number) => {
    const v = { ...view, rot: (view.rot + d + 360) % 360, x: 0, y: 0, zoom: 1 };
    // a fixed format keeps its orientation relative to the picture: portrait ↔ landscape with the image
    const o: Orient = ratio !== "free" && ratio !== "1:1" ? (orient === "landscape" ? "portrait" : "landscape") : orient;
    setOrient(o);
    change(v);
    refit(v, ratio, o);
  };
  const pickRatio = (r: Ratio) => { setRatio(r); setChanged(true); refit(view, r, orient); };
  const pickOrient = (o: Orient) => { setOrient(o); setChanged(true); refit(view, ratio, o); };
  const reset = () => {
    const o: Orient = img && img.naturalHeight > img.naturalWidth ? "portrait" : "landscape";
    setView(START); setRatio(fixed ?? "free"); setOrient(o); setChanged(true);
    refit(START, fixed ?? "free", o);
  };

  const pos = (e: React.PointerEvent) => {
    const b = canvas.current!.getBoundingClientRect();
    return { x: (e.clientX - b.left) / (scale || 1), y: (e.clientY - b.top) / (scale || 1) };
  };
  const onDown = (e: React.PointerEvent) => {
    if (!img) return;
    canvas.current?.setPointerCapture(e.pointerId);
    const p = pos(e);
    pointers.current.set(e.pointerId, p);
    if (pointers.current.size === 2) { // pinch: zoom
      const [a, b] = [...pointers.current.values()];
      pinch.current = { d: Math.hypot(a.x - b.x, a.y - b.y), v: view };
      drag.current = null;
      return;
    }
    const h = hit(crop, p.x, p.y, rv != null);
    if (h === "inside") drag.current = { mode: "move", sx: p.x, sy: p.y, r: crop };
    else if (h) drag.current = { mode: "resize", hx: h.hx, hy: h.hy, r: crop };
    else drag.current = { mode: "pan", sx: p.x, sy: p.y, v: view };
  };
  const onMove = (e: React.PointerEvent) => {
    const p = pos(e);
    if (pointers.current.has(e.pointerId)) pointers.current.set(e.pointerId, p);
    if (pinch.current && pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()];
      zoomTo(pinch.current.v, pinch.current.v.zoom * (Math.hypot(a.x - b.x, a.y - b.y) / Math.max(1, pinch.current.d)));
      return;
    }
    const d = drag.current;
    if (!d) {
      const h = img ? hit(crop, p.x, p.y, rv != null) : null;
      canvas.current!.style.cursor = h === "inside" ? "move" : h ? (h.hx && h.hy ? (h.hx === h.hy ? "nwse-resize" : "nesw-resize") : h.hx ? "ew-resize" : "ns-resize") : "grab";
      return;
    }
    setChanged(true);
    if (d.mode === "pan") setView({ ...d.v, x: d.v.x + p.x - d.sx, y: d.v.y + p.y - d.sy });
    else if (d.mode === "move") setCrop(clampMove({ ...d.r, x: d.r.x + p.x - d.sx, y: d.r.y + p.y - d.sy }, size.W, size.H));
    else setCrop(resize(d, p.x, p.y, rv, size.W, size.H));
  };
  const onUp = (e: React.PointerEvent) => {
    pointers.current.delete(e.pointerId);
    if (pointers.current.size < 2) pinch.current = null;
    drag.current = null;
  };
  // wheel zoom (non-passive, so the page doesn't scroll)
  useEffect(() => {
    const c = canvas.current;
    if (!c) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      setView((v) => {
        const zoom = Math.min(MAX_ZOOM, Math.max(1, v.zoom * Math.exp(-e.deltaY / 400)));
        const k = zoom / v.zoom;
        return { ...v, zoom, x: v.x * k, y: v.y * k };
      });
      setChanged(true);
    };
    c.addEventListener("wheel", onWheel, { passive: false });
    return () => c.removeEventListener("wheel", onWheel);
  }, [img]);

  const apply = async () => {
    if (!img || !file) return;
    setBusy(true);
    try {
      const edited = await render(img, view, crop, size.W, size.H, file.name);
      const original = opts.state ? file : await normalizeOriginal(img, file.name); // a restored original is normalized already
      onDone({ file: edited, original, edit: { v: 1, view, crop, ratio, orient } });
    } catch {
      setFailed(true);
      setBusy(false);
    }
  };

  return (
    <GuardedDialog open={!!file} onClose={busy ? undefined : () => onDone(null)} dirty={changed} fullWidth maxWidth="sm" fullScreen={small}
      data-testid="image-editor">
      <DialogTitle>{t("title")}</DialogTitle>
      <DialogContent>
        {failed && <Alert severity="error" sx={{ mb: 1 }}>{t("loadError")}</Alert>}
        <Box ref={measure} sx={{ width: "100%", position: "relative", borderRadius: 1, overflow: "hidden", bgcolor: "#1e1e1e", minHeight: 200 }}>
          {!img && !failed && <Box sx={{ position: "absolute", inset: 0, display: "grid", placeItems: "center" }}><CircularProgress /></Box>}
          <canvas ref={canvas} data-testid="image-editor-stage" onPointerDown={onDown} onPointerMove={onMove} onPointerUp={onUp} onPointerCancel={onUp}
            style={{ display: "block", width: dispW, height: dispW * (STAGE_H / STAGE_W), touchAction: "none", cursor: "grab" }} />
        </Box>
        <Stack spacing={1.5} sx={{ mt: 2 }}>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <Tooltip title={t("zoomOut")}><span><IconButton size="small" onClick={() => zoomTo(view, view.zoom / 1.25)} disabled={!img}><ZoomOutRoundedIcon /></IconButton></span></Tooltip>
            <Slider size="small" min={1} max={MAX_ZOOM} step={0.01} value={view.zoom} disabled={!img} aria-label={t("zoom")}
              onChange={(_, z) => zoomTo(view, z as number)} data-testid="image-editor-zoom" />
            <Tooltip title={t("zoomIn")}><span><IconButton size="small" onClick={() => zoomTo(view, view.zoom * 1.25)} disabled={!img}><ZoomInRoundedIcon /></IconButton></span></Tooltip>
          </Stack>
          <Stack direction="row" spacing={1} sx={{ alignItems: "center" }}>
            <Tooltip title={t("rotateLeft")}><span><IconButton size="small" onClick={() => rotate(-90)} disabled={!img} data-testid="image-editor-rotate-left"><RotateLeftRoundedIcon /></IconButton></span></Tooltip>
            <Tooltip title={t("rotateRight")}><span><IconButton size="small" onClick={() => rotate(90)} disabled={!img} data-testid="image-editor-rotate-right"><RotateRightRoundedIcon /></IconButton></span></Tooltip>
            <Tooltip title={t("straighten")}><StraightenRoundedIcon fontSize="small" sx={{ color: "text.secondary", ml: 1 }} /></Tooltip>
            <Slider size="small" min={-45} max={45} step={0.5} value={view.fine} disabled={!img} aria-label={t("straighten")} track={false}
              marks={[{ value: 0 }]} valueLabelDisplay="auto" valueLabelFormat={(v) => `${v}°`}
              onChange={(_, f) => change({ ...view, fine: f as number })} data-testid="image-editor-straighten" />
            <Typography variant="caption" color="text.secondary" sx={{ minWidth: 36, textAlign: "right" }}>{view.fine}°</Typography>
          </Stack>
          {fixed ? (
            <Typography variant="body2" color="text.secondary" data-testid="image-editor-fixed">{t("fixedFormat", { ratio: fixed })}</Typography>
          ) : <Stack direction="row" spacing={1} useFlexGap sx={{ alignItems: "center", flexWrap: "wrap" }}>
            <Typography variant="body2" sx={{ fontWeight: 600, mr: 0.5 }}>{t("format")}</Typography>
            <ToggleButtonGroup size="small" exclusive value={ratio} onChange={(_, r) => r && pickRatio(r)} disabled={!img} data-testid="image-editor-ratio">
              {RATIOS.map((r) => <ToggleButton key={r} value={r} data-testid={`image-editor-ratio-${r}`}>{r === "free" ? t("free") : r}</ToggleButton>)}
            </ToggleButtonGroup>
            <ToggleButtonGroup size="small" exclusive value={orient} onChange={(_, o) => o && pickOrient(o)}
              disabled={!img || ratio === "free" || ratio === "1:1"} data-testid="image-editor-orient">
              <ToggleButton value="portrait" aria-label={t("portrait")} data-testid="image-editor-portrait">
                <Tooltip title={t("portrait")}><CropPortraitRoundedIcon fontSize="small" /></Tooltip>
              </ToggleButton>
              <ToggleButton value="landscape" aria-label={t("landscape")} data-testid="image-editor-landscape">
                <Tooltip title={t("landscape")}><CropLandscapeRoundedIcon fontSize="small" /></Tooltip>
              </ToggleButton>
            </ToggleButtonGroup>
          </Stack>}
          <Typography variant="caption" color="text.secondary">{t("hint")}</Typography>
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button startIcon={<RestartAltRoundedIcon />} onClick={reset} disabled={!img || busy} sx={{ mr: "auto" }}>{t("reset")}</Button>
        <Button onClick={() => onDone(null)} disabled={busy}>{t("cancel")}</Button>
        <Button variant="contained" onClick={() => void apply()} disabled={!img || busy} data-testid="image-editor-apply"
          startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>
          {t("apply")}
        </Button>
      </DialogActions>
    </GuardedDialog>
  );
}

/** Editor for an image before it is uploaded: `edit(file, opts)` opens it and resolves with the result (null =
 *  cancelled); `editKey(key, opts)` edits an uploaded question image again – from its kept original with the previous
 *  state when there is one, else from the image itself. Render `editor` once. */
export function useImageEditor(tenant?: string): {
  editor: ReactNode;
  edit: (file: File, opts?: ImageEditOptions) => Promise<ImageEditResult | null>;
  editKey: (key: string, opts?: ImageEditOptions) => Promise<ImageEditResult | null>;
} {
  const [file, setFile] = useState<File | null>(null);
  const [opts, setOpts] = useState<ImageEditOptions>({});
  const resolver = useRef<((r: ImageEditResult | null) => void) | null>(null);
  const edit = useCallback((f: File, o: ImageEditOptions = {}) => new Promise<ImageEditResult | null>((res) => {
    resolver.current?.(null);
    resolver.current = res;
    setOpts(o);
    setFile(f);
  }), []);
  const editKey = useCallback(async (key: string, o: ImageEditOptions = {}) => {
    const q = (path: string) => withTenant(`/api/uploads/${path}?key=${encodeURIComponent(key)}`, tenant);
    let state: ImageEditState | null = null;
    let url = mediaUrl(key)!;
    try {
      const src = await fetch(q("source"), { credentials: "include" });
      if (src.ok) {
        const j = (await src.json()) as { original: boolean; edit: ImageEditState | null };
        if (j.original) {
          url = q("original");
          state = j.edit?.v === 1 ? j.edit : null;
        }
      }
    } catch { /* fall back to the image itself */ }
    const r = await fetch(url, { credentials: "include" });
    if (!r.ok) return null;
    const blob = await r.blob();
    const f = new File([blob], "image.jpg", { type: blob.type || "image/jpeg" });
    // a fixed format different from the saved one: start fresh from the original
    if (state && o.ratio && state.ratio !== o.ratio) state = null;
    if (!state && url !== mediaUrl(key)) return edit(new File([blob], "image.orig.jpg", { type: "image/jpeg" }), { ...o, state: null });
    return edit(f, { ...o, state });
  }, [edit, tenant]);
  const onDone = (r: ImageEditResult | null) => {
    resolver.current?.(r);
    resolver.current = null;
    setFile(null);
  };
  return { editor: <ImageEditorDialog file={file} opts={opts} onDone={onDone} />, edit, editKey };
}
