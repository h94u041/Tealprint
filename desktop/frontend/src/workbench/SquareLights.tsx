import { lightTitle, type Light } from "./lights";

// The small square lights at the end of a one-line work card (spec 27).

export default function SquareLights({ list }: { list: Light[] }) {
  if (!list.length) return null;
  return (
    <span className="lights">
      {list.map((l) => (
        <span key={l.tone} className={`light ${l.tone}`} title={lightTitle(l)} aria-label={lightTitle(l)}>
          {l.n}
        </span>
      ))}
    </span>
  );
}
