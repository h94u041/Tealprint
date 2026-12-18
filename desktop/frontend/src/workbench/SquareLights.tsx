import { lightTitle, type Light } from "./lights";

// The small square lights: the colour is the state, the number how many. Given
// somewhere to lead, each one opens what it counts.

export default function SquareLights({ list, onPick }: { list: Light[]; onPick?: (l: Light) => void }) {
  if (!list.length) return null;
  return (
    <span className="lights">
      {list.map((l) =>
        onPick ? (
          <span
            key={l.tone}
            className={`light ${l.tone} pick`}
            role="button"
            tabIndex={0}
            title={`${lightTitle(l)}（點一下看這些）`}
            aria-label={lightTitle(l)}
            onPointerDown={(e) => e.stopPropagation()}
            onClick={(e) => {
              e.stopPropagation();
              e.preventDefault();
              onPick(l);
            }}
            onKeyDown={(e) => {
              if (e.key !== "Enter" && e.key !== " ") return;
              e.stopPropagation();
              e.preventDefault();
              onPick(l);
            }}
          >
            {l.n}
          </span>
        ) : (
          <span key={l.tone} className={`light ${l.tone}`} title={lightTitle(l)} aria-label={lightTitle(l)}>
            {l.n}
          </span>
        ),
      )}
    </span>
  );
}
