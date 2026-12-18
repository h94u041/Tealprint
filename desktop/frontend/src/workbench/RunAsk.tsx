import { useState } from "react";
import type { HandAsk, PortBusy, PortChoice } from "../api/client";

// What is asked right where you pressed, before something runs: the hands rules
// about a command, and what to do about a port that is taken.

/** A question of the hands rules, answered right where it was asked. */
export function AskBox(props: { ask: HandAsk; what: string; onAnswer: (allow: "once" | "always" | null) => void }) {
  return (
    <div className="verify-ask">
      <div>
        {props.what}要你允許才會執行：<code>{props.ask.command}</code>（{props.ask.reason}）
      </div>
      <div className="row">
        <button className="vsc-button" onClick={() => props.onAnswer("once")}>
          允許這一次
        </button>
        <button className="vsc-button secondary" onClick={() => props.onAnswer("always")}>
          允許，這個專案以後不再問
        </button>
        <button className="vsc-button secondary" onClick={() => props.onAnswer(null)}>
          不允許
        </button>
      </div>
    </div>
  );
}

/** A port that is taken: replace what is on it, name another, or never be asked again. */
export function PortQuestion(props: { busy: PortBusy; disabled?: boolean; onAnswer: (choice: PortChoice | null) => void }) {
  const { busy, onAnswer } = props;
  const [number, setNumber] = useState(busy.free ? String(busy.free) : "");
  const name = busy.managed ? `TealPrint 正在執行的「${busy.managed}」` : busy.holder ? busy.holder.name || "不明的程式" : "不明的程式";
  const who = busy.holder && !busy.managed ? `${name}（PID ${busy.holder.pid}）` : name;
  const replaceable = !busy.why && (!!busy.managed || !!busy.holder);
  const port = Number(number);
  return (
    <div className="verify-ask port-question">
      <div>
        <b>{busy.port}</b> 埠已經被 {who} 占用，這個服務現在開不起來。
      </div>
      <div className="port-choice">
        <button className="vsc-button secondary" disabled={props.disabled || !replaceable} onClick={() => onAnswer({ choice: "replace", pid: busy.holder?.pid })}>
          換掉：停掉{busy.managed ? "它" : ` ${name}`}，改由這個服務使用 {busy.port}
        </button>
        {!replaceable && <span className="hint">不能換掉：{busy.why ?? "看不出是哪個程式占用"}</span>}
      </div>
      <div className="port-choice">
        <label>
          另外指定：
          <input type="number" min={1} max={65535} value={number} onChange={(e) => setNumber(e.target.value)} aria-label="另外指定的埠" />
        </label>
        <button className="vsc-button secondary" disabled={props.disabled || !(port >= 1 && port <= 65535)} onClick={() => onAnswer({ choice: "other", number: port })}>
          用這個埠開啟
        </button>
      </div>
      <div className="port-choice">
        <button className="vsc-button secondary" disabled={props.disabled || !busy.free} onClick={() => onAnswer({ choice: "free", always: true })}>
          之後不需詢問，直接找空的埠開啟{busy.free ? `（這次會用 ${busy.free}）` : ""}
        </button>
        <span className="hint">這個專案以後都這樣，可以在驗證頁取消</span>
      </div>
      <div className="row">
        <button className="link" onClick={() => onAnswer(null)}>
          先不開
        </button>
      </div>
    </div>
  );
}
