import type { Skeleton } from "../api/client";

// Layout rules (spec 13.2): height = dependency layer (core at the bottom);
// manually placed blocks never move; other blocks lean toward the blocks they
// are built on but keep a minimum distance. Pure and deterministic, so the
// same skeleton always gives the same picture.

export const LAYER_HEIGHT = 1.7;
export const MIN_DISTANCE = 3.2;

export interface Placed {
  x: number;
  y: number;
  z: number;
  manual: boolean;
}

export function layout(sk: Skeleton): Map<string, Placed> {
  const blocks = sk.nodes.filter((n) => n.type === "Block" && !n.parent);
  const ids = new Set(blocks.map((b) => b.id));
  const deps = new Map<string, string[]>();
  for (const e of sk.edges) {
    if (e.type === "depends_on" && ids.has(e.from) && ids.has(e.to)) {
      deps.set(e.from, [...(deps.get(e.from) ?? []), e.to]);
    }
  }

  const out = new Map<string, Placed>();
  const byLayer = new Map<number, typeof blocks>();
  for (const b of blocks) byLayer.set(b.layer, [...(byLayer.get(b.layer) ?? []), b]);

  // Lowest layers first, so dependencies are placed before their dependents.
  for (const layer of [...byLayer.keys()].sort((a, b) => a - b)) {
    const row = byLayer.get(layer)!.sort((a, b) => a.id.localeCompare(b.id));
    const radius = row.length === 1 ? 0 : Math.max(MIN_DISTANCE, (row.length * MIN_DISTANCE) / (2 * Math.PI));
    const placedRow: string[] = [];
    row.forEach((b, i) => {
      const y = layer * LAYER_HEIGHT;
      if (b.position) {
        out.set(b.id, { x: b.position[0], y, z: b.position[1], manual: true });
        placedRow.push(b.id);
        return;
      }
      const angle = (i / row.length) * Math.PI * 2 + layer * 0.6;
      let x = Math.cos(angle) * radius;
      let z = Math.sin(angle) * radius;
      // Lean toward what this block is built on.
      const under = (deps.get(b.id) ?? []).map((d) => out.get(d)).filter((p): p is Placed => !!p);
      if (under.length) {
        const cx = under.reduce((s, p) => s + p.x, 0) / under.length;
        const cz = under.reduce((s, p) => s + p.z, 0) / under.length;
        x = x * 0.5 + cx * 0.5;
        z = z * 0.5 + cz * 0.5;
      }
      out.set(b.id, { x, y, z, manual: false });
      placedRow.push(b.id);
    });
    separate(placedRow, out);
  }
  return out;
}

// Push automatically placed blocks in one layer apart until they keep MIN_DISTANCE.
function separate(ids: string[], pos: Map<string, Placed>) {
  for (let iter = 0; iter < 40; iter++) {
    let moved = false;
    for (let i = 0; i < ids.length; i++) {
      for (let j = i + 1; j < ids.length; j++) {
        const a = pos.get(ids[i])!;
        const b = pos.get(ids[j])!;
        const dx = b.x - a.x;
        const dz = b.z - a.z;
        const dist = Math.hypot(dx, dz) || 0.001;
        if (dist >= MIN_DISTANCE) continue;
        const push = (MIN_DISTANCE - dist) / 2;
        const ux = dx / dist;
        const uz = dz / dist;
        if (!a.manual && !b.manual) {
          a.x -= ux * push; a.z -= uz * push;
          b.x += ux * push; b.z += uz * push;
        } else if (!a.manual) {
          a.x -= ux * push * 2; a.z -= uz * push * 2;
        } else if (!b.manual) {
          b.x += ux * push * 2; b.z += uz * push * 2;
        }
        moved = true;
      }
    }
    if (!moved) return;
  }
}
