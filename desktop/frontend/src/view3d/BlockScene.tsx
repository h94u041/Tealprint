import { Canvas, ThreeEvent, useFrame } from "@react-three/fiber";
import { Html, Line, OrbitControls } from "@react-three/drei";
import { createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import * as THREE from "three";
import type { Skeleton, SkeletonNode } from "../api/client";
import { Ring } from "../FlowPanel";
import { layout, Placed } from "./layout";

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
}

export default function BlockScene({ skeleton, selected, building, warnings, highlight, paused, onSelect, onMove }: Props) {
  const placed = useMemo(() => layout(skeleton), [skeleton]);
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

  return (
    <Canvas frameloop={paused ? "never" : "always"} camera={{ position: [11, 9 + topLayer, 13], fov: 45 }} onPointerMissed={() => onSelect(null)}>
      <Palette.Provider value={light ? PALETTES.light : PALETTES.dark}>
      <color attach="background" args={[light ? "#f3f4f6" : "#141414"]} />
      <ambientLight intensity={0.6} />
      <gridHelper key={light ? "light" : "dark"} args={light ? [60, 30, "#b9d6db", "#dde6e8"] : [60, 30, "#1d3238", "#222a2d"]} position={[0, -0.5, 0]} />
      {deps.map((e) => {
        const a = pos(e.from)!;
        const b = pos(e.to)!;
        return <Current key={e.id} from={[a.x, a.y - SIZE[1] / 2, a.z]} to={[b.x, b.y + SIZE[1] / 2, b.z]} />;
      })}
      {blocks.map((n) => (
        <Block
          key={n.id}
          node={n}
          at={pos(n.id)!}
          selected={selected === n.id}
          progress={building.get(n.id)}
          warnings={warnings.get(n.id) ?? 0}
          lit={highlight.has(n.id)}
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
      <OrbitControls makeDefault enabled={!dragging} target={[0, topLayer * 0.8, 0]} maxPolarAngle={Math.PI * 0.49} />
      </Palette.Provider>
    </Canvas>
  );
}

interface BlockProps {
  node: SkeletonNode;
  at: Placed;
  selected: boolean;
  progress?: number;
  warnings: number;
  lit: boolean;
  onSelect: () => void;
  onDragState: (dragging: boolean) => void;
  onDrag: (x: number, z: number) => void;
  onDrop: (x: number, z: number) => void;
}

// A glass block: faint fill, state carried by the edge lines (spec 13.1).
function Block({ node, at, selected, progress, warnings, lit, onSelect, onDragState, onDrag, onDrop }: BlockProps) {
  const planned = node.status === "planned";
  const partial = node.status === "partial";
  const edges = useMemo(() => new THREE.EdgesGeometry(new THREE.BoxGeometry(...SIZE)), []);
  const drag = useRef<{ plane: THREE.Plane; offset: THREE.Vector3; start: THREE.Vector3; moved: boolean } | null>(null);
  const [hover, setHover] = useState(false);
  const pal = useContext(Palette);

  const opacity = node.provisional ? 0.35 : planned ? 0.6 : partial ? 0.75 : 1;
  const lineWidth = selected ? 2.5 : hover ? 1.8 : 1.2;

  const down = (e: ThreeEvent<PointerEvent>) => {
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
    <group position={[at.x, at.y, at.z]}>
      <mesh
        onPointerDown={down}
        onPointerMove={move}
        onPointerUp={up}
        onPointerOver={(e) => (e.stopPropagation(), setHover(true))}
        onPointerOut={() => setHover(false)}
      >
        <boxGeometry args={SIZE} />
        <meshBasicMaterial color={pal.line} transparent opacity={planned ? 0.015 : selected ? 0.12 : 0.05} depthWrite={false} />
      </mesh>
      <BlockEdges geometry={edges} dashed={planned} opacity={opacity} width={lineWidth} />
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
      {progress !== undefined && <BuildGlow />}
      <Html center position={[0, SIZE[1] / 2 + 0.35, 0]} style={{ pointerEvents: "none" }} zIndexRange={[10, 0]}>
        <div className={`label ${planned ? "planned" : ""} ${partial ? "partial" : ""} ${node.provisional ? "provisional" : ""} ${lit ? "lit" : ""}`}>
          {progress !== undefined && <Ring value={progress} size={18} />}
          {node.name ?? node.id.slice(0, 8)}
          {partial && <span className="tag">部分</span>}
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
function Current({ from, to }: { from: [number, number, number]; to: [number, number, number] }) {
  const pal = useContext(Palette);
  const ref = useRef<any>(null);
  useFrame((_, dt) => {
    if (ref.current) ref.current.material.dashOffset -= dt * 0.6;
  });
  return <Line ref={ref} points={[from, to]} color={pal.line} lineWidth={1} transparent opacity={0.45} dashed dashSize={0.3} gapSize={0.2} />;
}
