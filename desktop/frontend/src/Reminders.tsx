import { useEffect, useState } from "react";
import type { CoreClient, Reminder } from "./api/client";
import { errorWords } from "./workbench/errors";
import ErrorLine from "./workbench/ErrorLine";

// Future directions brought up when you touch a block (spec 6): opening it,
// sending a request for it, or a proposal reaching it. Review opens the
// memory; Accept makes a pending one long-term memory; Ignore stops it for
// this block.

export default function Reminders(props: {
  client: CoreClient;
  blocks: string[];
  version?: number;
  names?: Map<string, string>;
  onReview: () => void;
  /** Read but not shown (a proposal shows them when its 提醒 chip is opened). */
  hidden?: boolean;
  /** How many there are, whenever that changes. */
  onCount?: (n: number) => void;
}) {
  const { client } = props;
  const [list, setList] = useState<Reminder[]>([]);
  const [err, setErr] = useState<string | null>(null);
  const [reload, setReload] = useState(0);
  const key = props.blocks.join(",");

  useEffect(() => {
    if (!key) return setList([]);
    let live = true;
    client.reminders(key.split(",")).then(
      (rs) => live && setList(rs),
      () => live && setList([]),
    );
    return () => {
      live = false;
    };
  }, [client, key, props.version, reload]);
  const { onCount } = props;
  useEffect(() => onCount?.(list.length), [onCount, list.length]);

  if (list.length === 0 || props.hidden) return null;
  const act = (fn: () => Promise<unknown>) => {
    setErr(null);
    fn().then(
      () => setReload((n) => n + 1),
      (e) => setErr(errorWords(e)),
    );
  };
  return (
    <div className="reminders">
      {list.map((r) => (
        <div key={r.id} className="reminder">
          <span className="reminder-kind">未來方向</span>
          <span className="reminder-text">
            {r.text}
            {r.tier === "pending" && <span className="tag">待確認</span>}
            {props.names && props.blocks.length > 1 && <span className="hint">（{props.names.get(r.block) ?? r.block}）</span>}
          </span>
          <span className="reminder-actions">
            <button className="link" onClick={props.onReview} title="打開記憶">
              Review
            </button>
            {r.tier === "pending" && (
              <button className="link" onClick={() => act(() => client.acceptMemory(r.id))} title="確認成長期記憶">
                Accept
              </button>
            )}
            <button className="link" onClick={() => act(() => client.ignoreReminder(r.id, r.block))} title="這個積木不再提醒">
              Ignore
            </button>
          </span>
        </div>
      ))}
      {err && <ErrorLine text={err} />}
    </div>
  );
}
