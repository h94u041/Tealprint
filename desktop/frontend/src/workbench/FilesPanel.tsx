import { useEffect, useMemo, useState } from "react";
import type { CoreClient, FileEntry } from "../api/client";
import { fileTree, type TreeDir } from "./code";
import { IconChevron, IconCollapse, IconFile, IconFolder, IconRefresh } from "./Icons";
import { errorWords } from "./errors";

// 檔案 (spec 28): the project's files as tig tracks them, like VS Code's
// explorer. Each file shows, faintly, the block that owns it; opening one
// reads it on the main screen, where a function or block can be marked as
// where a request starts.

export default function FilesPanel(props: {
  client: CoreClient;
  projectName: string;
  names: Map<string, string>;
  version: number;
  activePath: string | null;
  onOpen: (path: string) => void;
  onHighlight: (ids: string[]) => void;
}) {
  const { client } = props;
  const [files, setFiles] = useState<FileEntry[] | null>(null);
  const [truncated, setTruncated] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // Folders you opened; the top level starts open.
  const [open, setOpen] = useState<Set<string>>(new Set());
  const [tick, setTick] = useState(0);

  useEffect(() => {
    let live = true;
    client
      .files()
      .then((r) => {
        if (!live) return;
        setFiles(r.files);
        setTruncated(r.truncated);
        setError(null);
      })
      .catch((e) => live && setError(errorWords(e)));
    return () => {
      live = false;
    };
  }, [client, props.version, tick]);

  const tree = useMemo(() => fileTree(files ?? []), [files]);
  const toggle = (path: string) =>
    setOpen((s) => {
      const next = new Set(s);
      next.has(path) ? next.delete(path) : next.add(path);
      return next;
    });

  const dir = (d: TreeDir, depth: number) => {
    const isOpen = open.has(d.path);
    return (
      <div key={d.path}>
        <div className="tree-row" style={{ paddingLeft: 8 + depth * 12 }} onClick={() => toggle(d.path)} title={d.path}>
          <span className="tree-twisty">
            <IconChevron open={isOpen} size={14} />
          </span>
          <IconFolder size={15} className="tree-icon folder" />
          <span className="tree-label">{d.name}</span>
        </div>
        {isOpen && children(d, depth + 1)}
      </div>
    );
  };
  const file = (f: FileEntry, depth: number) => {
    const name = f.path.slice(f.path.lastIndexOf("/") + 1);
    const owner = f.block ? props.names.get(f.block) : undefined;
    return (
      <div
        key={f.path}
        className={`tree-row file ${props.activePath === f.path ? "active" : ""}`}
        style={{ paddingLeft: 8 + depth * 12 }}
        title={owner ? `${f.path} · 屬於「${owner}」` : `${f.path} · 沒有歸屬的積木`}
        onClick={() => props.onOpen(f.path)}
        onMouseEnter={() => f.block && props.onHighlight([f.block])}
        onMouseLeave={() => f.block && props.onHighlight([])}
      >
        <span className="tree-twisty" />
        <IconFile size={14} className="tree-icon" />
        <span className="tree-label">{name}</span>
        {owner && <span className="tree-desc owner">{owner}</span>}
      </div>
    );
  };
  const children = (d: TreeDir, depth: number) => (
    <>
      {d.dirs.map((x) => dir(x, depth))}
      {d.files.map((f) => file(f, depth))}
    </>
  );

  return (
    <div className="view explorer files">
      <div className="view-header">
        <span>檔案</span>
        <span className="view-actions">
          <button title="重新整理" onClick={() => setTick((t) => t + 1)}>
            <IconRefresh size={14} />
          </button>
          <button title="全部摺疊" onClick={() => setOpen(new Set())}>
            <IconCollapse size={14} />
          </button>
        </span>
      </div>
      <div className="section-header">
        <IconChevron open size={14} />
        <span>{props.projectName || "沒有開啟專案"}</span>
        {files && <span className="section-count">{files.length} 個檔案</span>}
      </div>
      <div className="tree" role="tree">
        {error && <div className="view-empty">讀不到檔案：{error}</div>}
        {!files && !error && <div className="view-empty">載入檔案…</div>}
        {files?.length === 0 && <div className="view-empty">這個資料夾還沒有檔案。施工後，新的檔案會出現在這裡。</div>}
        {files && children(tree, 0)}
        {truncated && <div className="hint">檔案太多，只列出前 20000 個。</div>}
      </div>
    </div>
  );
}
