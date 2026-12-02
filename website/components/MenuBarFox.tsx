"use client";
import { useEffect, useRef, useState } from "react";

// The Fennec menu bar icon, drawn exactly like the app's status item
// (native/macos/Fennec.swift, foxIcon): an 18-point template fox whose ears,
// eyes and tilt follow the shared twitch in native/macos/UI/fox-motion.json
// (exported to /demo-native/ by cmd/export-website-ui). Each change of
// `twitch` plays it once, eased like the app with cubic-bezier(.3, 0, .3, 1).

type Pose = [left: number, right: number, eye: number, body: number];
type Motion = { duration_ms: number; frames: number[][] };
const resting: Pose = [0, 0, 1, 0];

function foxPath([left, right]: Pose) {
  const l = (x: number, y: number) => `${x + 1.2 * left} ${y + 1.4 * left}`;
  const r = (x: number, y: number) => `${x - 1.2 * right} ${y + 1.4 * right}`;
  return `M1.5 10.8L${l(1.5, 2.2)}C${l(1.5, 1.3)} ${l(2, 1.3)} ${l(2.5, 1.7)}L9 5.8L${r(15.5, 1.7)}C${r(16, 1.3)} ${r(16.5, 1.3)} ${r(16.5, 2.2)}L16.5 10.8L9.6 16.1C9.2 16.5 8.8 16.5 8.4 16.1Z`
    + `M${l(2.25, 3.1)}L4.65 8L2.25 9.7Z`
    + `M${r(15.75, 3.1)}L13.35 8L15.75 9.7Z`;
}

function ellipse(x: number, y: number, w: number, h: number) {
  const rx = w / 2, ry = h / 2, cx = x + rx, cy = y + ry;
  return `M${cx - rx} ${cy}a${rx} ${ry} 0 1 0 ${w} 0a${rx} ${ry} 0 1 0 ${-w} 0Z`;
}

// Same easing the app solves numerically: x(u) = .9v²u + .9vu² + u³, y(u) = 3vu² + u³.
function ease(t: number) {
  if (t <= 0 || t >= 1) return t <= 0 ? 0 : 1;
  let low = 0, high = 1;
  for (let i = 0; i < 16; i++) {
    const u = (low + high) / 2, v = 1 - u;
    if (0.9 * v * v * u + 0.9 * v * u * u + u * u * u < t) low = u; else high = u;
  }
  const u = (low + high) / 2;
  return 3 * (1 - u) * u * u + u * u * u;
}

function poseAt(frames: number[][], progress: number): Pose {
  const upper = Math.max(1, frames.findIndex(f => f[0] >= progress));
  const a = frames[upper - 1], b = frames[upper];
  const t = ease(Math.max(0, Math.min(1, (progress - a[0]) / (b[0] - a[0] || 1))));
  return [1, 2, 3, 4].map(i => a[i] + (b[i] - a[i]) * t) as Pose;
}

let motionRequest: Promise<Motion | null> | null = null;
const loadMotion = () => motionRequest ??= fetch("/demo-native/fox-motion.json")
  .then(response => response.ok ? response.json() as Promise<Motion> : null)
  .then(json => json && json.frames?.length >= 2 && json.duration_ms > 0 ? json : null)
  .catch(() => null);

export default function MenuBarFox({ twitch }: { twitch: number }) {
  const [pose, setPose] = useState<Pose>(resting);
  const frame = useRef(0);
  useEffect(() => {
    if (twitch === 0 || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    let cancelled = false;
    loadMotion().then(motion => {
      if (!motion || cancelled) return;
      const started = performance.now();
      const tick = (now: number) => {
        const progress = (now - started) / motion.duration_ms;
        if (progress >= 1) { setPose(resting); return; }
        setPose(poseAt(motion.frames, progress));
        frame.current = requestAnimationFrame(tick);
      };
      cancelAnimationFrame(frame.current);
      frame.current = requestAnimationFrame(tick);
    });
    return () => { cancelled = true; cancelAnimationFrame(frame.current); setPose(resting); };
  }, [twitch]);
  const [, , eye, body] = pose;
  const face = ellipse(5.3, 10.85 - 0.95 * eye, 1.9, 1.9 * eye) + ellipse(10.8, 10.85 - 0.95 * eye, 1.9, 1.9 * eye) + ellipse(8, 13.1, 2, 2);
  return (
    <svg className="menubar-fox" width="18" height="18" viewBox="0 0 18 18" aria-hidden="true">
      <path transform={body ? `rotate(${body} 9 13.5)` : undefined} fillRule="evenodd" d={foxPath(pose) + face}/>
    </svg>
  );
}
