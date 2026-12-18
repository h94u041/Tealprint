import { Canvas, invalidate, useFrame, useThree } from "@react-three/fiber";
import { Html, Line, OrbitControls } from "@react-three/drei";
import { type ComponentProps, createContext, type PointerEvent as ReactPointerEvent, type RefObject, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import * as THREE from "three";
import type { Skeleton, SkeletonNode } from "../api/client";
import { Ring } from "../FlowPanel";
import BlockBadge from "../workbench/BlockBadge";
import { followDrag, loadOffsets, RESET_LABELS, saveOffsets, type Offset } from "../workbench/drag";
import { useFloats } from "../workbench/floats";
import type { TigFilter } from "../workbench/place";
import type { Standing } from "../workbench/standing";
import { layout, Placed } from "./layout";

// The 3D view only displays what tig says (spec 32): nothing here is moved or
// kept; the next skeleton is the truth.

// The teal lines are TealPrint's own art; on the light theme they are darker to read.
const PALETTES = {
  dark: { line: new THREE.Color("#2de2e6"), lit: new THREE.Color("#ffd166") },
  light: { line: new THREE.Color("#0b8f94"), lit: new THREE.Color("#d99a00") },
};
const Palette = createContext(PALETTES.dark);
const SIZE: [number, number, number] = [2.4, 0.9, 1.4];

// Labels go into one element that is there from the start. Otherwise drei's
// Html moves them once the canvas connects its events, building each label's
// root again on the same element; with React 19 the old root's late unmount
// could leave a label empty (a block without its name).
const LabelHost = createContext<RefObject<HTMLDivElement | null> | undefined>(undefined);
function Label(props: ComponentProps<typeof Html>) {
  const host = useContext(LabelHost);
  return <Html portal={host as RefObject<HTMLElement>} {...props} />;
}

// The scene follows the workbench theme (the --vsc-scene colour in theme.css).
function useLightTheme() {
  const read = () => document.documentElement.dataset.theme === "light";
  const [light, setLight] = useState(read);
  useEffect(() => {
    const watch = new MutationObserver(() => setLight(read()));
    watch.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
    return () => watch.disconnect();
  }, []);
  return light;
}

interface Props {
  skeleton: Skeleton;
  selected: string | null;
  /** Feature areas under construction and their progress (0..1). */
  building: Map<string, number>;
  /** Feature areas lit up because something about them is under the pointer. */
  highlight: Set<string>;
  /** Hidden behind another tab: stop drawing. */
  paused?: boolean;
  onSelect: (id: string | null) => void;
  /** The blocks opened, outermost first (spec 13.1: open a block to see inside). */
  openPath?: string[];
  /** What is inside the innermost opened block, once loaded. */
  inside?: Inside | "loading" | null;
  onOpen?: (id: string) => void;
  /** The blocks in Focus (spec 5.4): a faint glow on them and on what contains them. */
  focus?: string[];
  /** W4: the blocks of the construction tab shown; the camera turns to them. */
  look?: string[];
  /** How much pending proposals and the construction change each block (spec 13.1), the highest per block. */
  degrees?: Map<string, string>;
  /** Where each block stands against tig: drawn on its label. */
  tig?: Map<string, Standing>;
  /** A square on a label was clicked: those sentences of that block. */
  onLight?: (id: string, filter: TigFilter) => void;
  /** The block's link to the verification page. */
  onVerify?: (id: string) => void;
  /** The pointer is on a block, or left it: other screens light what goes with it. */
  onHover?: (id: string | null) => void;
  /** Where the labels moved are remembered; absent, only until it closes. */
  labelsKey?: string | null;
}


// 修改程度 (spec 13.1): the block's lines take the colour of the change.
export const DEGREE_COLORS: Record<string, THREE.Color> = {
  small: new THREE.Color("#4da3ff"),
  notable: new THREE.Color("#ffd166"),
  major: new THREE.Color("#ff5c7a"),
};

// The page is in the background: draw nothing (spec 13.4).
function usePageVisible() {
  const [visible, setVisible] = useState(() => document.visibilityState !== "hidden");
  useEffect(() => {
    const on = () => setVisible(document.visibilityState !== "hidden");
    document.addEventListener("visibilitychange", on);
    return () => document.removeEventListener("visibilitychange", on);
  }, []);
  return visible;
}

// The layout is computed in a worker (spec 13.4): the first one right away so
// the skeleton shows at once, later ones in the background. An answer for an
// older skeleton is dropped.
let layoutWorker: Worker | null | undefined;
function worker(): Worker | null {
  if (layoutWorker === undefined) {
    try {
      layoutWorker = new Worker(new URL("./layout.worker.ts", import.meta.url), { type: "module" });
    } catch {
      layoutWorker = null;
    }
  }
  return layoutWorker;
}
function useLayout(skeleton: Skeleton): Map<string, Placed> {
  // Blocks are worked out from tig: they can change with no new event.
  const key = skeleton.nodes.map((n) => n.id + ":" + n.layer).join(",");
  const [placed, setPlaced] = useState<{ key: string; map: Map<string, Placed> }>(() => ({ key, map: layout(skeleton) }));
  useEffect(() => {
    if (placed.key === key) return;
    const w = worker();
    if (!w) return setPlaced({ key, map: layout(skeleton) });
    const answer = (e: MessageEvent<{ seq: string; placed: [string, Placed][] }>) => {
      if (e.data.seq === key) setPlaced({ key, map: new Map(e.data.placed) });
    };
    const failed = () => setPlaced({ key, map: layout(skeleton) });
    w.addEventListener("message", answer);
    w.addEventListener("error", failed);
    w.postMessage({ seq: key, skeleton });
    return () => {
      w.removeEventListener("message", answer);
      w.removeEventListener("error", failed);
    };
  }, [key]);
  return placed.map;
}

const GLIDE_SECONDS = 0.55;

// Blocks glide to new places instead of jumping (spec 13.2, 13.3). Returns the
// positions to draw and a stepper to run each frame.
function useGlide(target: Map<string, Placed>) {
  const [shown, setShown] = useState<Map<string, Placed> | null>(null);
  const drawn = useRef(target);
  const anim = useRef<{ from: Map<string, Placed>; t: number } | null>(null);
  const last = useRef(target);
  useLayoutEffect(() => {
    if (last.current === target) return;
    last.current = target;
    const from = drawn.current;
    const moved = [...target].some(([id, p]) => {
      const f = from.get(id);
      return f && (Math.abs(f.x - p.x) + Math.abs(f.y - p.y) + Math.abs(f.z - p.z) > 0.01);
    });
    if (!moved) {
      anim.current = null;
      drawn.current = target;
      setShown(null);
      return;
    }
    anim.current = { from, t: 0 };
    setShown(blend(from, target, 0));
  }, [target]);
  const step = (dt: number) => {
    const a = anim.current;
    if (!a) return false;
    a.t = Math.min(1, a.t + dt / GLIDE_SECONDS);
    if (a.t >= 1) {
      anim.current = null;
      drawn.current = target;
      setShown(null);
      return true;
    }
    const k = a.t < 0.5 ? 4 * a.t ** 3 : 1 - (-2 * a.t + 2) ** 3 / 2;
    const now = blend(a.from, target, k);
    drawn.current = now;
    setShown(now);
    return true;
  };
  return { positions: shown ?? target, step };
}

function blend(from: Map<string, Placed>, to: Map<string, Placed>, k: number): Map<string, Placed> {
  const out = new Map<string, Placed>();
  for (const [id, p] of to) {
    const f = from.get(id) ?? p;
    out.set(id, { ...p, x: f.x + (p.x - f.x) * k, y: f.y + (p.y - f.y) * k, z: f.z + (p.z - f.z) * k });
  }
  return out;
}

// Runs a stepper on every drawn frame and asks for the next while it has work.
function Stepper({ step }: { step: (dt: number) => boolean }) {
  useFrame((_, dt) => {
    if (step(Math.min(dt, 0.1))) invalidate();
  });
  return null;
}

/** The inside of an opened block: its commits or folders. */
export interface Inside {
  id: string;
  nodes: SkeletonNode[];
  note?: string;
}

const ROW_DEPTH = 1.8;

/** Where everything inside an opened block stands: rows, in order. */
function placeInside(inside: Inside, at: Placed) {
  const nodes = inside.nodes;
  const width = Math.max(3, Math.ceil(Math.sqrt(nodes.length)));
  const lines: SkeletonNode[][] = [];
  for (let i = 0; i < nodes.length; i += width) lines.push(nodes.slice(i, i + width));
  if (lines.length === 0) lines.push([]);
  const where = new Map<string, Placed>();
  lines.forEach((l, li) => {
    l.forEach((n, i) => {
      where.set(n.id, {
        x: at.x + (i - (l.length - 1) / 2) * INNER_GAP,
        y: at.y + 0.2,
        z: at.z + (li - (lines.length - 1) / 2) * ROW_DEPTH,
        manual: false,
      });
    });
  });
  const cols = Math.max(2, ...lines.map((l) => l.length));
  const size: [number, number, number] = [cols * INNER_GAP + 1, 2.4, (lines.length - 1) * ROW_DEPTH + 2.2];
  const center: [number, number, number] = [at.x, at.y + 0.6, at.z];
  return { where, size, center };
}
type InsidePlace = ReturnType<typeof placeInside>;

export default function BlockScene({ skeleton, selected, building, highlight, paused, onSelect, openPath = [], inside = null, onOpen, focus, look, degrees, tig, onLight, onVerify, onHover, labelsKey }: Props) {
  const base = useLayout(skeleton);
  // Labels are moved on the screen, not in the scene: blocks stay where tig puts them.
  const [offsets, setOffsets] = useState<Record<string, Offset>>(() => loadOffsets(labelsKey));
  useEffect(() => setOffsets(loadOffsets(labelsKey)), [labelsKey]);
  const moveLabel = useCallback(
    (id: string, to: Offset | null) =>
      setOffsets((all) => {
        const next = { ...all };
        if (to) next[id] = to;
        else delete next[id];
        saveOffsets(labelsKey, next);
        return next;
      }),
    [labelsKey],
  );
  useEffect(() => {
    const reset = () => {
      saveOffsets(labelsKey, {});
      setOffsets({});
    };
    window.addEventListener(RESET_LABELS, reset);
    return () => window.removeEventListener(RESET_LABELS, reset);
  }, [labelsKey]);
  const labels = { offsets, moveLabel, tig, onLight, onHover, onVerify };
  const visible = usePageVisible();
  const parentOf = useMemo(() => new Map(skeleton.nodes.map((n) => [n.id, n.parent])), [skeleton]);
  const areaOf = (id: string) => {
    for (let i = 0; i < 32 && parentOf.get(id); i++) id = parentOf.get(id)!;
    return id;
  };
  // Focus glows on the block and on every block that contains it, so it shows at any level.
  const focused = useMemo(() => {
    const out = new Set<string>();
    for (let id of focus ?? []) {
      out.add(id);
      for (let i = 0; i < 32 && parentOf.get(id); i++) out.add((id = parentOf.get(id)!));
    }
    return out;
  }, [focus, parentOf]);
  const labelHost = useRef<HTMLDivElement>(null);
  const placed = base;
  const glide = useGlide(placed);
  const pos = (id: string): Placed | undefined => {
    // A block that just appeared is not in the glide yet: it stands where it is placed.
    return glide.positions.get(id) ?? placed.get(id);
  };

  // Feature areas only; their inner features are listed in the detail panel.
  const blocks = skeleton.nodes.filter((n) => n.type === "Block" && !n.parent);
  // Two blocks that change the same files.
  const deps = skeleton.edges.filter((e) => e.type === "shares_files" && placed.has(e.from) && placed.has(e.to));
  const topLayer = Math.max(0, ...blocks.map((b) => b.layer));
  const light = useLightTheme();
  const palette = light ? PALETTES.light : PALETTES.dark;
  const opened = openPath.length > 0;
  const names = useMemo(() => new Map(skeleton.nodes.map((n) => [n.id, n.name ?? n.id])), [skeleton]);
  // The room: where the opened area stands, and how far the camera stays.
  const room = useMemo(() => {
    if (!opened) return null;
    const at = pos(openPath[0]);
    if (!at) return null;
    const place = placeInside(inside && inside !== "loading" ? inside : { id: "", nodes: [] }, at);
    return { at, place, distance: 6 + Math.max(place.size[0], place.size[2]) * 0.95 };
  }, [opened, openPath, inside, glide.positions]);
  // W4: where the construction's blocks stand, and how far to keep to see them all.
  const lookKey = (look ?? []).join(",");
  const lookAt = useMemo(() => {
    const at = [...new Set((look ?? []).map(areaOf))].map((id) => placed.get(id)).filter((p): p is Placed => !!p);
    if (at.length === 0) return null;
    const c = [0, 1, 2].map((k) => at.reduce((s, p) => s + [p.x, p.y, p.z][k], 0) / at.length) as [number, number, number];
    const spread = Math.max(0, ...at.map((p) => Math.hypot(p.x - c[0], p.z - c[2])));
    return { at: c, distance: 8 + spread * 2 };
  }, [lookKey, placed]);

  return (
    <div className="scene-host" ref={labelHost}>
    <Canvas frameloop={paused || !visible ? "never" : "demand"} camera={{ position: [11, 9 + topLayer, 13], fov: 45 }} onPointerMissed={() => onSelect(null)}>
      <LabelHost.Provider value={labelHost}>
      <Palette.Provider value={light ? PALETTES.light : PALETTES.dark}>
      <color attach="background" args={[light ? "#f3f4f6" : "#141414"]} />
      <ambientLight intensity={0.6} />
      <Stepper step={glide.step} />
      <gridHelper key={light ? "light" : "dark"} args={light ? [60, 30, "#b9d6db", "#dde6e8"] : [60, 30, "#1d3238", "#222a2d"]} position={[0, -0.5, 0]} />
      {!opened &&
        deps.map((e) => {
          const a = pos(e.from)!;
          const b = pos(e.to)!;
          return <Line key={e.id} points={[[a.x, a.y, a.z], [b.x, b.y, b.z]]} color={palette.line} lineWidth={1} transparent opacity={0.4} dashed={false} />;
        })}
      {opened && room && <Room place={room.place} inside={inside} openPath={openPath} names={names} />}
      {opened && room && inside && inside !== "loading" && (
        <InsideBlocks inside={inside} place={room.place} selected={selected} highlight={highlight} focused={focused} onSelect={onSelect} degrees={degrees} labels={labels} />
      )}
      <CameraRig
        target={room ? room.place.center : lookAt ? lookAt.at : [0, topLayer * 0.8, 0]}
        distance={room ? room.distance : lookAt ? lookAt.distance : null}
        home={[11, 9 + topLayer, 13]}
      />
      {blocks.filter((n) => pos(n.id)).map((n) => (
        <Block
          key={n.id}
          node={n}
          faded={opened}
          onOpen={onOpen && !opened ? () => onOpen(n.id) : undefined}
          at={pos(n.id)!}
          selected={selected === n.id}
          progress={building.get(n.id)}
          lit={highlight.has(n.id)}
          focus={!opened && focused.has(n.id)}
          degree={degrees?.get(n.id)}
          onSelect={() => onSelect(n.id)}
          labels={labels}
        />
      ))}
      <OrbitControls makeDefault maxPolarAngle={Math.PI * 0.49} />
      </Palette.Provider>
      </LabelHost.Provider>
    </Canvas>
    </div>
  );
}

interface LabelStuff {
  offsets: Record<string, Offset>;
  moveLabel: (id: string, to: Offset | null) => void;
  tig?: Map<string, Standing>;
  onLight?: (id: string, filter: TigFilter) => void;
  onHover?: (id: string | null) => void;
  onVerify?: (id: string) => void;
}

interface BlockProps {
  labels?: LabelStuff;
  node: SkeletonNode;
  at: Placed;
  /** Something else is open: this one stays as faint context and does not react. */
  faded?: boolean;
  onOpen?: () => void;
  /** Smaller blocks inside an opened one. */
  scale?: number;
  selected: boolean;
  progress?: number;
  lit: boolean;
  /** In Focus: a faint glow (spec 5.4). */
  focus?: boolean;
  /** 修改程度 of a pending proposal or the construction: the lines take its colour. */
  degree?: string;
  onSelect: () => void;
}

// A block's name can be a whole sentence: its label keeps the start.
function short(name: string) {
  const chars = [...name];
  return chars.length > 16 ? chars.slice(0, 15).join("") + "…" : name;
}

// A glass block: faint fill, state carried by the edge lines (spec 13.1).
function Block({ node, at, selected, progress, lit, focus, degree, onSelect, faded, onOpen, scale, labels }: BlockProps) {
  const planned = node.status === "planned";
  const partial = node.status === "partial";
  const edges = useMemo(() => new THREE.EdgesGeometry(new THREE.BoxGeometry(...SIZE)), []);
  const [hover, setHover] = useState(false);
  // The 打開 button stays a moment after the pointer leaves the block, so it can be reached.
  const [peek, setPeek] = useState(false);
  const floating = useFloats().get(node.id);
  const hiding = useRef<number | undefined>(undefined);
  const show = () => {
    window.clearTimeout(hiding.current);
    setPeek(true);
  };
  const hideSoon = () => {
    window.clearTimeout(hiding.current);
    hiding.current = window.setTimeout(() => setPeek(false), 450);
  };
  useEffect(() => () => window.clearTimeout(hiding.current), []);
  const pal = useContext(Palette);
  // While it is being moved it follows the pointer; let go, it is remembered.
  const [moving, setMoving] = useState<Offset | null>(null);
  const placedAt = labels?.offsets[node.id];
  const off = moving ?? placedAt;
  // A click opens the block beside the graph, which shrinks it and moves every label.
  // So it waits to see whether a second click is coming, or that one would land elsewhere.
  const clickWaiting = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(clickWaiting.current), []);
  const clickLabel = () => {
    if (clickWaiting.current !== undefined) {
      window.clearTimeout(clickWaiting.current);
      clickWaiting.current = undefined;
      if (placedAt) labels?.moveLabel(node.id, null);
      else onOpen?.();
      return;
    }
    clickWaiting.current = window.setTimeout(() => {
      clickWaiting.current = undefined;
      onSelect();
    }, 260);
  };
  const pressLabel = (e: ReactPointerEvent) => {
    if (e.button !== 0 || faded || (e.target as HTMLElement).closest("button,[role=button]")) return;
    e.stopPropagation();
    const [x0, y0] = placedAt ?? [0, 0];
    followDrag(e, {
      move: (dx, dy) => setMoving([x0 + dx, y0 + dy]),
      end: (dx, dy) => {
        setMoving(null);
        labels?.moveLabel(node.id, [x0 + dx, y0 + dy]);
      },
      click: clickLabel,
    });
  };
  const onLight = labels?.onLight;

  const opacity = (planned ? 0.6 : partial ? 0.75 : 1) * (faded ? 0.12 : 1);
  const lineWidth = selected ? 2.5 : hover ? 1.8 : 1.2;

  return (
    <group position={[at.x, at.y, at.z]} scale={scale}>
      <mesh
        onClick={(e) => {
          if (faded || e.delta > 4) return;
          e.stopPropagation();
          onSelect();
        }}
        onDoubleClick={(e) => {
          if (!onOpen || faded) return;
          e.stopPropagation();
          onOpen();
        }}
        onPointerOver={(e) => !faded && (e.stopPropagation(), setHover(true), show(), labels?.onHover?.(node.id))}
        onPointerOut={() => (setHover(false), hideSoon(), labels?.onHover?.(null))}
      >
        <boxGeometry args={SIZE} />
        <meshBasicMaterial color={pal.line} transparent opacity={planned ? 0.015 : selected ? 0.12 : 0.05} depthWrite={false} />
      </mesh>
      <BlockEdges geometry={edges} dashed={planned} opacity={opacity} width={lineWidth} color={degree ? DEGREE_COLORS[degree] : undefined} />
      {lit && (
        <group scale={1.06}>
          <BlockEdges geometry={edges} dashed={false} opacity={1} width={3} color={pal.lit} />
        </group>
      )}
      {selected && (
        <mesh scale={1.08}>
          <boxGeometry args={SIZE} />
          <meshBasicMaterial color={pal.line} transparent opacity={0.06} depthWrite={false} side={THREE.BackSide} />
        </mesh>
      )}
      {focus && <FocusGlow edges={edges} />}
      {progress !== undefined && <BuildGlow edges={edges} color={degree ? DEGREE_COLORS[degree] : undefined} />}
      <Label center position={[0, SIZE[1] / 2 + 0.35, 0]} style={{ pointerEvents: "none" }} zIndexRange={[10, 0]}>
        <div
          className={`label ${planned ? "planned" : ""} ${partial ? "partial" : ""} ${node.provisional ? "provisional" : ""} ${lit ? "lit" : ""} ${focus ? "focus" : ""} ${faded ? "faded" : ""} ${moving ? "moving" : ""} ${off ? "placed" : ""}`}
          style={{ pointerEvents: faded ? "none" : "auto", transform: off ? `translate(${off[0]}px, ${off[1]}px)` : undefined }}
          title="點一下打開；拖曳可以移開，免得擋住其他積木；移開後點兩下放回原位"
          onPointerDown={pressLabel}
          onMouseEnter={() => {
            if (faded) return;
            setHover(true);
            show();
            labels?.onHover?.(node.id);
          }}
          onMouseLeave={() => {
            setHover(false);
            hideSoon();
            labels?.onHover?.(null);
          }}
        >
          {off && Math.hypot(off[0], off[1]) > 24 && (
            <svg className="label-lead" width="1" height="1" aria-hidden="true">
              <line x1="0" y1="0" x2={-off[0]} y2={-off[1]} />
            </svg>
          )}
          {progress !== undefined && <Ring value={progress} size={18} />}
          {short(node.name ?? node.id)}
          {floating?.map((f) => (
            <span key={f.key} className={`float-text ${f.tone}`}>
              {f.text}
              <small>{f.about}</small>
            </span>
          ))}
          {partial && <span className="tag">部分</span>}
          {peek && onOpen && !faded && (
            <button
              className="label-look"
              style={{ pointerEvents: "auto" }}
              title="打開：看它的 hashid 或資料夾（也可以點兩下積木）"
              onMouseEnter={show}
              onMouseLeave={hideSoon}
              onClick={(e) => {
                e.stopPropagation();
                setPeek(false);
                onOpen();
              }}
            >
              打開
            </button>
          )}
          {peek && labels?.onVerify && !faded && (
            <button
              className="label-look"
              style={{ pointerEvents: "auto" }}
              title="到驗證頁看這個積木的實作成果"
              onMouseEnter={show}
              onMouseLeave={hideSoon}
              onClick={(e) => {
                e.stopPropagation();
                setPeek(false);
                labels.onVerify?.(node.id);
              }}
            >
              驗證
            </button>
          )}
          {!faded && (
            <span className="label-badge">
              <BlockBadge standing={labels?.tig?.get(node.id)} compact onLight={onLight ? (f) => onLight(node.id, f) : undefined} />
            </span>
          )}
        </div>
      </Label>
    </group>
  );
}

// Glow is drawn only with lines (spec 13.4): wider, fainter copies of the
// block's edges, which costs far less than see-through shells.
function edgePoints(geometry: THREE.EdgesGeometry): [number, number, number][] {
  const arr = geometry.attributes.position.array as Float32Array;
  const out: [number, number, number][] = [];
  for (let i = 0; i < arr.length; i += 3) out.push([arr[i], arr[i + 1], arr[i + 2]]);
  return out;
}

// Focus: a faint, still halo around the block (the user asked for 淡淡的).
function FocusGlow({ edges }: { edges: THREE.EdgesGeometry }) {
  const pal = useContext(Palette);
  const points = useMemo(() => edgePoints(edges), [edges]);
  return (
    <>
      <group scale={1.05}>
        <Line points={points} segments color={pal.line} lineWidth={5} transparent opacity={0.12} depthWrite={false} />
      </group>
      <group scale={1.1}>
        <Line points={points} segments color={pal.line} lineWidth={9} transparent opacity={0.05} depthWrite={false} />
      </group>
    </>
  );
}

function BlockEdges({ geometry, dashed, opacity, width, color }: { geometry: THREE.EdgesGeometry; dashed: boolean; opacity: number; width: number; color?: THREE.Color }) {
  const pal = useContext(Palette);
  const points = useMemo(() => edgePoints(geometry), [geometry]);
  return (
    <Line
      points={points}
      segments
      color={color ?? pal.line}
      lineWidth={width}
      transparent
      opacity={opacity}
      dashed={dashed}
      dashSize={0.18}
      gapSize={0.12}
    />
  );
}

// A block under construction: its edges pulse, in the colour of the change.
function BuildGlow({ edges, color }: { edges: THREE.EdgesGeometry; color?: THREE.Color }) {
  const pal = useContext(Palette);
  const points = useMemo(() => edgePoints(edges), [edges]);
  const inner = useRef<any>(null);
  const outer = useRef<any>(null);
  useFrame(({ clock }) => {
    const t = (Math.sin(clock.elapsedTime * 3) + 1) / 2;
    if (inner.current) inner.current.material.opacity = 0.25 + 0.35 * t;
    if (outer.current) outer.current.material.opacity = 0.06 + 0.12 * t;
    invalidate();
  });
  return (
    <>
      <group scale={1.04}>
        <Line ref={inner} points={points} segments color={color ?? pal.line} lineWidth={4} transparent depthWrite={false} />
      </group>
      <group scale={1.12}>
        <Line ref={outer} points={points} segments color={color ?? pal.line} lineWidth={10} transparent depthWrite={false} />
      </group>
    </>
  );
}

// The opened block as a room: a large faint shell around what is inside, with
// a loading sign until the inside arrives (the inner layer is loaded on demand).
function Room({ place, inside, openPath, names }: { place: InsidePlace; inside: Inside | "loading" | null; openPath: string[]; names: Map<string, string> }) {
  const pal = useContext(Palette);
  const { size, center } = place;
  const edges = useMemo(() => new THREE.EdgesGeometry(new THREE.BoxGeometry(...size)), [size[0], size[1], size[2]]);
  const title = openPath.map((id) => names.get(id) ?? id).join(" › ");
  const shown = inside && inside !== "loading" ? inside : null;
  return (
    <group position={center}>
      <mesh>
        <boxGeometry args={size} />
        <meshBasicMaterial color={pal.line} transparent opacity={0.025} depthWrite={false} side={THREE.BackSide} />
      </mesh>
      <BlockEdges geometry={edges} dashed={false} opacity={0.35} width={1} />
      <Label center position={[0, size[1] / 2 + 0.4, 0]} style={{ pointerEvents: "none" }} zIndexRange={[10, 0]}>
        <div className="label room-label">
          {title}
          {inside === "loading" && <span className="room-loading"> · 載入內部…</span>}
          {shown?.note && <span className="room-loading"> · {shown.note}</span>}
          {shown && !shown.note && shown.nodes.length === 0 && <span className="room-loading"> · 裡面是空的</span>}
        </div>
      </Label>
    </group>
  );
}

const INNER_GAP = 2.1;
const INNER_SCALE = 0.62;

// What is inside an opened block: the same glass blocks, smaller.
function InsideBlocks(props: {
  inside: Inside;
  place: InsidePlace;
  selected: string | null;
  highlight: Set<string>;
  focused: Set<string>;
  degrees?: Map<string, string>;
  onSelect: (id: string | null) => void;
  labels: LabelStuff;
}) {
  const { inside, place } = props;
  return (
    <>
      {inside.nodes.map((n) => (
        <Block
          key={n.id}
          node={n}
          at={place.where.get(n.id)!}
          scale={INNER_SCALE}
          selected={props.selected === n.id}
          lit={props.highlight.has(n.id)}
          focus={props.focused.has(n.id)}
          degree={props.degrees?.get(n.id)}
          onSelect={() => props.onSelect(n.id)}
          labels={props.labels}
        />
      ))}
    </>
  );
}

// Moves the camera smoothly to look at a point from a distance when either
// changes; otherwise it leaves the camera to the user.
function CameraRig({ target, distance, home }: { target: [number, number, number]; distance: number | null; home: [number, number, number] }) {
  const { camera, controls } = useThree() as unknown as { camera: THREE.PerspectiveCamera; controls: { target: THREE.Vector3; update: () => void } | null };
  const goal = useRef<{ target: THREE.Vector3; position: THREE.Vector3 | null; t: number } | null>(null);
  const key = target.join(",") + "|" + distance;
  const moved = useRef(false);
  useEffect(() => {
    const t = new THREE.Vector3(...target);
    // Back out: return to the wide view (not on the first look).
    let position: THREE.Vector3 | null = distance === null && moved.current ? new THREE.Vector3(...home) : null;
    moved.current = true;
    if (distance !== null) {
      const dir = camera.position.clone().sub(controls?.target ?? new THREE.Vector3()).normalize();
      if (dir.lengthSq() === 0) dir.set(0.6, 0.5, 0.6).normalize();
      position = t.clone().add(dir.multiplyScalar(distance));
    }
    goal.current = { target: t, position, t: 0 };
    invalidate();
  }, [key]);
  useFrame((_, dt) => {
    const g = goal.current;
    if (!g || !controls) return;
    g.t = Math.min(1, g.t + dt * 2.2);
    const k = 1 - Math.pow(1 - g.t, 3);
    controls.target.lerp(g.target, k * 0.25 + 0.05);
    if (g.position) camera.position.lerp(g.position, k * 0.25 + 0.05);
    controls.update();
    if (g.t >= 1) goal.current = null;
    else invalidate();
  });
  return null;
}

