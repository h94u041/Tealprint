import { useState } from "react";
import type { CoreClient } from "../api/client";
import { notify } from "./noticestore";

// 刪除 a construction (W3). One that changed nothing goes at once; one that
// changed files says which, and on 確定 a new construction takes them out with
// this one as its reference.

export default function RemoveButton(props: { client: CoreClient; id: string; busy: boolean; act: (fn: () => Promise<unknown>, ok?: string) => void; small?: boolean }) {
  const { client, id, act } = props;
  const [files, setFiles] = useState<string[] | null>(null);

  const ask = () =>
    act(async () => {
      const r = await client.removeChangeSet(id);
      if (r.needsConfirm) setFiles(r.files ?? []);
      else notify({ tone: "ok", text: "已從工作清單刪除這個施工。" });
    });

  if (files) {
    return (
      <div className="remove-confirm" onClick={(e) => e.stopPropagation()}>
        <div>
          這次施工改過 {files.length} 處：
          <span className="remove-files" title={files.join("\n")}>
            {files.slice(0, 4).join("、")}
            {files.length > 4 ? ` 等 ${files.length} 處` : ""}
          </span>
        </div>
        <div className="hint">刪除後會開一個施工，參考這次施工把改動拿掉；之後的施工也用到的部分會保留並說明。</div>
        <div className="row">
          <button onClick={() => setFiles(null)}>取消</button>
          <button className="danger" disabled={props.busy} onClick={() => act(() => client.removeChangeSet(id, true).then(() => setFiles(null)), "已刪除，並開了一個施工把它的改動拿掉。")}>
            確定刪除並移除改動
          </button>
        </div>
      </div>
    );
  }
  return (
    <button
      className={props.small ? "link remove-cs" : "remove-cs"}
      disabled={props.busy}
      onClick={(e) => {
        e.stopPropagation();
        ask();
      }}
      title="從工作清單刪除這個施工；改過檔案的會先問你，再開施工把改動拿掉"
    >
      刪除
    </button>
  );
}
