import { Canvas, ThreeEvent, useFrame, useThree } from "@react-three/fiber";
import { Html, Line, OrbitControls } from "@react-three/drei";
import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import * as THREE from "three";
import type { Skeleton, SkeletonEdge, SkeletonNode } from "../api/client";
import { Ring } from "../FlowPanel";
import { layout, MIN_DISTANCE, Placed } from "./layout";

// The 3D view only displays: every change goes back to the core through
// onMove, and the next skeleton is the truth (spec 13.4).

// The teal lines are TealPrint's own art; on the light theme they are darker to read.
const PALETTES = {
  dark: { line: new THREE.Color("#2de2e6"), lit: new THREE.Color("#ffd166") },
  light: { line: new THREE.Color("#0b8f94"), lit: new THREE.Color("#d99a00") },
};
const Palette = createContext(PALETTES.dark);
const SIZE: [number, number, number] = [2.4, 0.9, 1.4];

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
  /** Drift findings to handle, counted per feature area (spec 9). */
  warnings: Map<string, number>;
  /** Feature areas lit up because something about them is under the pointer. */
  highlight: Set<string>;
  /** Hidden behind another tab: stop drawing. */
  paused?: boolean;
  onSelect: (id: string | null) => void;
  onMove: (node: SkeletonNode, x: number, z: number) => Promise<void>;
  /** The blocks opened, outermost first (spec 13.1: open a block to see inside). */
  openPath?: string[];
  /** What is inside the innermost opened block, once loaded. */
  inside?: Inside | "loading" | null;
  /** Problems per block id, for the blocks shown inside. */
  issueCounts?: Map<string, number>;
  onOpen?: (id: string) => void;
  /** Which lines to draw (spec 13.1): dependencies (current), a batch, or what does not conform to the document. */
  lineView?: LineView;
  /** The blocks of the batch shown (any level; drawn at the level in view). */
  batch?: string[];
  /** The blocks in Focus (spec 5.4): a faint glow on them and on what contains them. */
  focus?: string[];
}

export type LineView = "deps" | "batch" | "docs";

// The other kinds of lines, each its own colour.
const BATCH_COLOR = new THREE.Color("#b39dff");
const MISMATCH_COLOR = new THREE.Color("#ff9f6b");
const GHOST_COLOR = new THREE.Color("#8a9099");

/** The inside of an opened block: its features and how they relate. */
export interface Inside {
  id: string;
  nodes: SkeletonNode[];
  edges: SkeletonEdge[];
  /** Which of them can be opened further. */
  openable: Set<string>;
}

export default function BlockScene({ skeleton, selected, building, warnings, highlight, paused, onSelect, onMove, openPath = [], inside = null, issueCounts, onOpen, lineView = "deps", batch, focus }: Props) {
  const base = useMemo(() => layout(skeleton), [skeleton]);
  // Lines other than dependencies change who sits where: a batch's blocks move
  // closer and onto one plane (spec 13.1).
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
  const batchAreas = useMemo(() => new Set(lineView === "batch" ? (batch ?? []).map(areaOf) : []), [lineView, batch, parentOf]);
  const mismatchAreas = useMemo(
    () => new Set(lineView === "docs" ? skeleton.nodes.filter((n) => n.docMismatch).map((n) => areaOf(n.id)) : []),
    [lineView, skeleton, parentOf],
  );
  const { placed, batchFocus } = useMemo(() => {
    if (batchAreas.size < 2) return { placed: base, batchFocus: null };
    // The batch gathers in a ring on one plane above everything, around where its blocks were.
    const ids = [...batchAreas].filter((id) => base.has(id)).sort();
    const members = ids.map((id) => base.get(id)!);
    const cx = members.reduce((s, p) => s + p.x, 0) / members.length;
    const cz = members.reduce((s, p) => s + p.z, 0) / members.length;
    const top = Math.max(...[...base.values()].map((p) => p.y));
    const radius = Math.max(MIN_DISTANCE * 0.75, (ids.length * MIN_DISTANCE) / (2 * Math.PI));
    const out = new Map(base);
    ids.forEach((id, i) => {
      const a = (i / ids.length) * Math.PI * 2;
      out.set(id, { ...base.get(id)!, x: cx + Math.cos(a) * radius, y: top + LIFT, z: cz + Math.sin(a) * radius });
    });
    return { placed: out, batchFocus: { at: [cx, top + LIFT, cz] as [number, number, number], distance: radius * 2.4 + 7 } };
  }, [base, batchAreas]);
  const [dragging, setDragging] = useState(false);
  // Positions being dragged or waiting for the core to confirm the move.
  const [overrides, setOverrides] = useState<Map<string, [number, number]>>(new Map());

  // A new skeleton is the truth: drop local positions once it arrives.
  useEffect(() => {
    if (!dragging) setOverrides(new Map());
  }, [skeleton.seq]);

  const pos = (id: string): Placed | undefined => {
    const p = placed.get(id);
    const o = overrides.get(id);
    return p && o ? { ...p, x: o[0], z: o[1] } : p;
  };

  // Feature areas only; their inner features are listed in the detail panel.
  const blocks = skeleton.nodes.filter((n) => n.type === "Block" && !n.parent);
  const deps = skeleton.edges.filter((e) => e.type === "depends_on" && placed.has(e.from) && placed.has(e.to));
  const topLayer = Math.max(0, ...blocks.map((b) => b.layer));
  const light = useLightTheme();
  const opened = openPath.length > 0;
  const names = useMemo(() => new Map(skeleton.nodes.map((n) => [n.id, n.name ?? n.id])), [skeleton]);
  // The room: where the opened area stands, and how far the camera stays.
  const room = useMemo(() => {
    if (!opened) return null;
    const at = pos(openPath[0]);
    if (!at) return null;
    const count = inside && inside !== "loading" ? inside.nodes.length : 4;
    return { at, distance: 5 + Math.sqrt(count) * 2.2 };
  }, [opened, openPath, inside, placed, overrides]);

  return (
    <Canvas frameloop={paused ? "never" : "always"} camera={{ position: [11, 9 + topLayer, 13], fov: 45 }} onPointerMissed={() => onSelect(null)}>
      <Palette.Provider value={light ? PALETTES.light : PALETTES.dark}>
      <color attach="background" args={[light ? "#f3f4f6" : "#141414"]} />
      <ambientLight intensity={0.6} />
      <gridHelper key={light ? "light" : "dark"} args={light ? [60, 30, "#b9d6db", "#dde6e8"] : [60, 30, "#1d3238", "#222a2d"]} position={[0, -0.5, 0]} />
      {!opened &&
        deps.map((e) => {
          const a = pos(e.from)!;
          const b = pos(e.to)!;
          // Only in the dependency view do the currents run; in other views they stay faint.
          return <Current key={e.id} from={[a.x, a.y - SIZE[1] / 2, a.z]} to={[b.x, b.y + SIZE[1] / 2, b.z]} faint={lineView !== "deps"} />;
        })}
      {!opened && lineView === "batch" && <BatchLines ids={[...batchAreas]} pos={pos} />}
      {!opened &&
        lineView === "docs" &&
        deps
          .filter((e) => mismatchAreas.has(e.from) && mismatchAreas.has(e.to))
          .map((e) => {
            const a = pos(e.from)!;
            const b = pos(e.to)!;
            return <Current key={"m" + e.id} from={[a.x, a.y, a.z]} to={[b.x, b.y, b.z]} color={MISMATCH_COLOR} width={2.5} />;
          })}
      {opened && room && <Room at={room.at} inside={inside} openPath={openPath} names={names} />}
      {opened && room && inside && inside !== "loading" && (
        <InsideBlocks
          inside={inside}
          at={room.at}
          selected={selected}
          highlight={highlight}
          focused={focused}
          issueCounts={issueCounts}
          onSelect={onSelect}
          onOpen={onOpen}
        />
      )}
      <CameraRig
        target={room ? [room.at.x, room.at.y + 0.6, room.at.z] : batchFocus ? batchFocus.at : [0, topLayer * 0.8, 0]}
        distance={room ? room.distance : batchFocus ? batchFocus.distance : null}
        home={[11, 9 + topLayer, 13]}
      />
      {blocks.map((n) => (
        <Block
          key={n.id}
          node={n}
          faded={opened || (lineView === "batch" && batchAreas.size > 0 && !batchAreas.has(n.id))}
          ghost={!opened && lineView === "docs" && !mismatchAreas.has(n.id)}
          tag={!opened && lineView === "docs" && mismatchAreas.has(n.id) ? "不符文檔" : undefined}
          onOpen={onOpen && !opened ? () => onOpen(n.id) : undefined}
          at={pos(n.id)!}
          selected={selected === n.id}
          progress={building.get(n.id)}
          warnings={warnings.get(n.id) ?? 0}
          lit={highlight.has(n.id)}
          focus={!opened && focused.has(n.id)}
          onSelect={() => onSelect(n.id)}
          onDragState={setDragging}
          onDrag={(x, z) => setOverrides((m) => new Map(m).set(n.id, [x, z]))}
          onDrop={(x, z) =>
            onMove(n, x, z).catch(() =>
              setOverrides((m) => {
                const next = new Map(m);
                next.delete(n.id);
                return next;
              }),
            )
          }
        />
      ))}
      <OrbitControls makeDefault enabled={!dragging} maxPolarAngle={Math.PI * 0.49} />
      </Palette.Provider>
    </Canvas>
  );
}

interface BlockProps {
  node: SkeletonNode;
  at: Placed;
  /** Something else is open: this one stays as faint context and does not react. */
  faded?: boolean;
  onOpen?: () => void;
  /** Smaller blocks inside an opened one. */
  scale?: number;
  /** The "not conforming" view's other blocks: a grey see-through style of their own. */
  ghost?: boolean;
  /** A word on the label (for example 不符文檔). */
  tag?: string;
  selected: boolean;
  progress?: number;
  warnings: number;
  lit: boolean;
  /** In Focus: a faint glow (spec 5.4). */
  focus?: boolean;
  onSelect: () => void;
  onDragState: (dragging: boolean) => void;
  onDrag: (x: number, z: number) => void;
  onDrop: (x: number, z: number) => void;
}

// A glass block: faint fill, state carried by the edge lines (spec 13.1).
function Block({ node, at, selected, progress, warnings, lit, focus, onSelect, onDragState, onDrag, onDrop, faded, onOpen, scale = 1, ghost, tag }: BlockProps) {
  const planned = node.status === "planned";
  const partial = node.status === "partial";
  const edges = useMemo(() => new THREE.EdgesGeometry(new THREE.BoxGeometry(...SIZE)), []);
  const drag = useRef<{ plane: THREE.Plane; offset: THREE.Vector3; start: THREE.Vector3; moved: boolean } | null>(null);
  const [hover, setHover] = useState(false);
  const pal = useContext(Palette);

  const opacity = ghost ? 0.28 : (node.provisional ? 0.35 : planned ? 0.6 : partial ? 0.75 : 1) * (faded ? 0.12 : 1);
  const lineWidth = selected ? 2.5 : hover ? 1.8 : 1.2;

  const down = (e: ThreeEvent<PointerEvent>) => {
    if (faded) return;
    e.stopPropagation();
    (e.target as Element).setPointerCapture(e.pointerId);
    const plane = new THREE.Plane(new THREE.Vector3(0, 1, 0), -at.y);
    const hit = new THREE.Vector3();
    e.ray.intersectPlane(plane, hit);
    drag.current = { plane, offset: new THREE.Vector3(at.x - hit.x, 0, at.z - hit.z), start: hit.clone(), moved: false };
    onDragState(true);
  };
  const move = (e: ThreeEvent<PointerEvent>) => {
    const d = drag.current;
    if (!d) return;
    const hit = new THREE.Vector3();
    if (!e.ray.intersectPlane(d.plane, hit)) return;
    if (!d.moved && hit.distanceTo(d.start) < 0.15) return;
    d.moved = true;
    onDrag(hit.x + d.offset.x, hit.z + d.offset.z);
  };
  const up = (e: ThreeEvent<PointerEvent>) => {
    const d = drag.current;
    drag.current = null;
    onDragState(false);
    if (!d) return;
    (e.target as Element).releasePointerCapture(e.pointerId);
    if (!d.moved) {
      onSelect();
      return;
    }
    const hit = new THREE.Vector3();
    if (e.ray.intersectPlane(d.plane, hit)) onDrop(hit.x + d.offset.x, hit.z + d.offset.z);
  };

  return (
    <group position={[at.x, at.y, at.z]} scale={scale}>
      <mesh
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onDoubleClick={(e) => {
          if (!onOpen || faded) return;
          e.stopPropagation();
          onOpen();
        }}
        onPointerOver={(e) => !faded && (e.stopPropagation(), setHover(true))}
        onPointerOut={() => setHover(false)}
      >
        <boxGeometry args={SIZE} />
        <meshBasicMaterial color={pal.line} transparent opacity={planned ? 0.015 : selected ? 0.12 : 0.05} depthWrite={false} />
      </mesh>
      <BlockEdges geometry={edges} dashed={planned} opacity={opacity} width={lineWidth} color={ghost ? GHOST_COLOR : tag ? MISMATCH_COLOR : undefined} />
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
      {focus && <FocusGlow />}
      {progress !== undefined && <BuildGlow />}
      <Html center position={[0, SIZE[1] / 2 + 0.35, 0]} style={{ pointerEvents: "none" }} zIndexRange={[10, 0]}>
        <div className={`label ${planned ? "planned" : ""} ${partial ? "partial" : ""} ${node.provisional ? "provisional" : ""} ${lit ? "lit" : ""} ${focus ? "focus" : ""} ${faded ? "faded" : ""} ${ghost ? "ghost" : ""}`}>
          {progress !== undefined && <Ring value={progress} size={18} />}
          {node.name ?? node.id.slice(0, 8)}
          {partial && <span className="tag">部分</span>}
          {tag && <span className="tag mismatch">{tag}</span>}
          {node.position && <span className="pin" title="手動擺放，版面不會移動它">📌</span>}
          {warnings > 0 && (
            <span className="warn" style={{ pointerEvents: "auto" }} title="有需要你處理的問題" onClick={onSelect}>
              ⚠ {warnings}
            </span>
          )}
        </div>
      </Html>
    </group>
  );
}

// Focus: a faint, still halo around the block (the user asked for 淡淡的).
function FocusGlow() {
  const pal = useContext(Palette);
  return (
    <>
      <mesh scale={1.12}>
        <boxGeometry args={SIZE} />
        <meshBasicMaterial color={pal.line} transparent opacity={0.07} depthWrite={false} side={THREE.BackSide} blending={THREE.AdditiveBlending} />
      </mesh>
      <mesh scale={1.24}>
        <boxGeometry args={SIZE} />
        <meshBasicMaterial color={pal.line} transparent opacity={0.035} depthWrite={false} side={THREE.BackSide} blending={THREE.AdditiveBlending} />
      </mesh>
    </>
  );
}

function BlockEdges({ geometry, dashed, opacity, width, color }: { geometry: THREE.EdgesGeometry; dashed: boolean; opacity: number; width: number; color?: THREE.Color }) {
  const pal = useContext(Palette);
  const points = useMemo(() => {
    const arr = geometry.attributes.position.array as Float32Array;
    const out: [number, number, number][] = [];
    for (let i = 0; i < arr.length; i += 3) out.push([arr[i], arr[i + 1], arr[i + 2]]);
    return out;
  }, [geometry]);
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

// A pulsing shell around a block under construction.
function BuildGlow() {
  const pal = useContext(Palette);
  const inner = useRef<THREE.MeshBasicMaterial>(null);
  const outer = useRef<THREE.MeshBasicMaterial>(null);
  useFrame(({ clock }) => {
    const t = (Math.sin(clock.elapsedTime * 3) + 1) / 2;
    if (inner.current) inner.current.opacity = 0.08 + 0.1 * t;
    if (outer.current) outer.current.opacity = 0.03 + 0.06 * t;
  });
  return (
    <>
      <mesh>
        <boxGeometry args={SIZE} />
        <meshBasicMaterial ref={inner} color={pal.line} transparent depthWrite={false} />
      </mesh>
      <mesh scale={1.15}>
        <boxGeometry args={SIZE} />
        <meshBasicMaterial ref={outer} color={pal.line} transparent depthWrite={false} side={THREE.BackSide} />
      </mesh>
    </>
  );
}

// A dependency line with a slow current flowing toward the block it is built on.
function Current({ from, to, color, width = 1, faint }: { from: [number, number, number]; to: [number, number, number]; color?: THREE.Color; width?: number; faint?: boolean }) {
  const pal = useContext(Palette);
  const ref = useRef<any>(null);
  useFrame((_, dt) => {
    if (ref.current && !faint) ref.current.material.dashOffset -= dt * 0.6;
  });
  return <Line ref={ref} points={[from, to]} color={color ?? pal.line} lineWidth={width} transparent opacity={faint ? 0.08 : color ? 0.85 : 0.45} dashed dashSize={0.3} gapSize={0.2} />;
}

// The opened block as a room: a large faint shell around what is inside, with
// a loading sign until the inside arrives (the inner layer is loaded on demand).
function Room({ at, inside, openPath, names }: { at: Placed; inside: Inside | "loading" | null; openPath: string[]; names: Map<string, string> }) {
  const pal = useContext(Palette);
  const n = inside && inside !== "loading" ? inside.nodes.length : 4;
  const cols = Math.max(2, Math.ceil(Math.sqrt(n)));
  const rows = Math.max(1, Math.ceil(n / cols));
  const size: [number, number, number] = [cols * INNER_GAP + 1, 2.4, rows * INNER_GAP + 1];
  const edges = useMemo(() => new THREE.EdgesGeometry(new THREE.BoxGeometry(...size)), [size[0], size[2]]);
  const title = openPath.map((id) => names.get(id) ?? id).join(" › ");
  return (
    <group position={[at.x, at.y + 0.6, at.z]}>
      <mesh>
        <boxGeometry args={size} />
        <meshBasicMaterial color={pal.line} transparent opacity={0.025} depthWrite={false} side={THREE.BackSide} />
      </mesh>
      <BlockEdges geometry={edges} dashed={false} opacity={0.35} width={1} />
      <Html center position={[0, size[1] / 2 + 0.4, 0]} style={{ pointerEvents: "none" }} zIndexRange={[10, 0]}>
        <div className="label room-label">
          {title}
          {inside === "loading" && <span className="room-loading"> · 載入內部…</span>}
          {inside && inside !== "loading" && inside.nodes.length === 0 && <span className="room-loading"> · 裡面沒有其他積木</span>}
        </div>
      </Html>
    </group>
  );
}

const INNER_GAP = 2.1;
const INNER_SCALE = 0.62;

// What is inside an opened block: the same glass blocks, smaller, on a grid,
// with the dependencies between them.
function InsideBlocks(props: {
  inside: Inside;
  at: Placed;
  selected: string | null;
  highlight: Set<string>;
  focused: Set<string>;
  issueCounts?: Map<string, number>;
  onSelect: (id: string | null) => void;
  onOpen?: (id: string) => void;
}) {
  const { inside, at } = props;
  const nodes = [...inside.nodes].sort((a, b) => (a.name ?? "").localeCompare(b.name ?? ""));
  const cols = Math.max(2, Math.ceil(Math.sqrt(nodes.length)));
  const rows = Math.max(1, Math.ceil(nodes.length / cols));
  const where = new Map<string, Placed>();
  nodes.forEach((n, i) => {
    const c = i % cols;
    const r = Math.floor(i / cols);
    where.set(n.id, { x: at.x + (c - (cols - 1) / 2) * INNER_GAP, y: at.y + 0.2, z: at.z + (r - (rows - 1) / 2) * INNER_GAP, manual: false });
  });
  const lift = (p: Placed): [number, number, number] => [p.x, p.y, p.z];
  return (
    <>
      {inside.edges
        .filter((e) => e.type === "depends_on" && where.has(e.from) && where.has(e.to))
        .map((e) => (
          <Current key={e.id} from={lift(where.get(e.from)!)} to={lift(where.get(e.to)!)} />
        ))}
      {nodes.map((n) => (
        <Block
          key={n.id}
          node={n}
          at={where.get(n.id)!}
          scale={INNER_SCALE}
          selected={props.selected === n.id}
          warnings={props.issueCounts?.get(n.id) ?? 0}
          lit={props.highlight.has(n.id)}
          focus={props.focused.has(n.id)}
          onSelect={() => props.onSelect(n.id)}
          onOpen={props.onOpen && inside.openable.has(n.id) ? () => props.onOpen!(n.id) : undefined}
          onDragState={() => {}}
          onDrag={() => {}}
          onDrop={() => {}}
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
  });
  return null;
}

// How high a batch's shared plane sits above the highest block.
const LIFT = 2.4;

// Same-batch lines: the batch's blocks joined one after another, a current of its own colour.
function BatchLines({ ids, pos }: { ids: string[]; pos: (id: string) => Placed | undefined }) {
  const points = ids.map(pos).filter((p): p is Placed => !!p);
  if (points.length < 2) return null;
  // A ring around the batch: each block to the next, closed when there are three or more.
  const pairs: [Placed, Placed][] = points.slice(1).map((p, i) => [points[i], p]);
  if (points.length > 2) pairs.push([points[points.length - 1], points[0]]);
  return (
    <>
      {pairs.map(([a, b], i) => (
        <Current key={i} from={[a.x, a.y, a.z]} to={[b.x, b.y, b.z]} color={BATCH_COLOR} width={2.5} />
      ))}
    </>
  );
}
