import type { TigFilter } from "./place";
import SquareLights from "./SquareLights";
import { filterOfLight, standingLights, type Standing } from "./standing";

// Where a block stands, the same everywhere: a bar for how much of what it says has
// code that is agreed and accepted, and a square for each kind of thing waiting.
// Clicking a square leads to those sentences. Props only: the 3D labels are drawn
// outside the app's contexts.

export default function BlockBadge(props: { standing?: Standing; compact?: boolean; onLight?: (filter: TigFilter) => void }) {
  const { standing: st } = props;
  if (!st) return null;
  const lights = standingLights(st);
  if (st.sentences === 0 && lights.length === 0) return null;
  const done = st.sentences ? st.matched / st.sentences : 0;
  const words = `已對照 ${st.matched} / ${st.sentences} 句`;
  return (
    <span className={`block-badge ${props.compact ? "compact" : ""}`}>
      {st.sentences > 0 && (
        <span className="badge-bar" title={words} role="img" aria-label={words}>
          <i style={{ width: `${Math.round(done * 100)}%` }} />
        </span>
      )}
      <SquareLights list={lights} onPick={props.onLight ? (l) => props.onLight!(filterOfLight(l)) : undefined} />
    </span>
  );
}
