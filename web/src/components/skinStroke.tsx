"use client";
// Skin accents for the SVG charts (org chart, family tree): the company skin (brand package with a gradient) paints
// the active, flowing connector along the brand gradient and gives the selected person a ring whose colours rotate.
// Other skins keep their plain colours: the CSS below only applies under html[data-skin="company"].
import { useEffect, useState } from "react";
import { useSkin } from "@/app/providers";
import { brandGradient } from "@/lib/brand";

/** sx rules for the chart container: flowing lines use their own gradient (--tg-grad), the halo becomes the rotating
 *  ring just outside the avatar's border (r: avatar radius; the border circle would otherwise cover it). */
export const skinStrokeSx = (uid: string, r: number) => ({
  'html[data-skin="company"] & .tg-flow': { stroke: "var(--tg-grad)", strokeOpacity: 1 },
  'html[data-skin="company"] & .tg-halo': { stroke: `url(#${uid}-ring)`, animation: "none", opacity: 1, r: `${r + 7}px`, strokeWidth: 3.5 },
});

/** Style for a flowing path: points its stroke at the path's own gradient (used only under the company skin). */
export const flowGradStyle = (uid: string, i: number) => ({ "--tg-grad": `url(#${uid}-flow-${i})` } as React.CSSProperties);

/** Gradient defs: the rotating ring + one gradient per flowing path (start → end of the path, updated by syncFlowGrad). */
export function SkinStrokeDefs({ uid, flows }: { uid: string; flows: number[] }) {
  const [reduced, setReduced] = useState(false);
  useEffect(() => { setReduced(matchMedia("(prefers-reduced-motion: reduce)").matches); }, []);
  const { brand } = useSkin();
  const grad = brandGradient(brand);
  const stops = grad.map((c, i) => <stop key={i} offset={i / (grad.length - 1)} stopColor={c} />);
  return (
    <>
      <linearGradient id={`${uid}-ring`} x1="0" y1="0" x2="1" y2="1">
        {stops}
        {!reduced && <animateTransform attributeName="gradientTransform" type="rotate" from="0 .5 .5" to="360 .5 .5" dur="2.4s" repeatCount="indefinite" />}
      </linearGradient>
      {flows.map((i) => <linearGradient key={i} id={`${uid}-flow-${i}`} gradientUnits="userSpaceOnUse" data-flow={i}>{stops}</linearGradient>)}
    </>
  );
}

/** Points a flow gradient from the start to the end of its path (call whenever the path's d changes). */
export function syncFlowGrad(svg: SVGSVGElement | null | undefined, uid: string, i: number, path: SVGPathElement | null | undefined) {
  const g = svg?.querySelector<SVGLinearGradientElement>(`[id="${uid}-flow-${i}"]`);
  if (!g || !path) return;
  const len = path.getTotalLength();
  if (!len) return;
  const a = path.getPointAtLength(0), b = path.getPointAtLength(len);
  // a degenerate gradient (start = end) would paint nothing: nudge it
  g.setAttribute("x1", String(a.x)); g.setAttribute("y1", String(a.y));
  g.setAttribute("x2", String(b.x === a.x && b.y === a.y ? b.x + 1 : b.x)); g.setAttribute("y2", String(b.y));
}
