import { Fragment, useState, type ReactNode } from "react";
import { DocRefsOff, DocText } from "./workbench/DocRefs";
import { IconChevron } from "./workbench/Icons";
import { parse, sectionLine, sections, type MdBlock, type MdSection } from "./workbench/md";
import { Shut } from "./workbench/Shut";

// A small Markdown renderer for what the builder says and for documents:
// headings, lists, tables, code blocks, quotes, bold, inline code and links.
// It builds React elements (never raw HTML), so nothing in the text can run
// as script. A document can be folded (spec 27): each section shows its
// heading and one line until clicked. In what is said (not a folded
// document), quotes of documents are linked to their place (DocRefs).

export function inline(text: string, key: string): ReactNode[] {
  const out: ReactNode[] = [];
  // A tig line mark (<tig l="c3d4e5"/>) is for tig, not for reading: it shows
  // nothing, unless it is quoted as code.
  const re = /(`[^`]+`|[ \t]*<tig(?:[ \t]+[A-Za-z][\w-]*="[^"\n]*")*[ \t]*\/>|\*\*[^*]+\*\*|\[[^\]]+\]\([^)\s]+\))/g;
  let last = 0;
  let m: RegExpExecArray | null;
  let i = 0;
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(<DocText key={`${key}-t${i}`} text={text.slice(last, m.index)} />);
    const t = m[0];
    const k = `${key}-${i++}`;
    if (t.startsWith("`")) out.push(<code key={k}>{t.slice(1, -1)}</code>);
    else if (t.trimStart().startsWith("<tig")) {
      // nothing to read
    } else if (t.startsWith("**")) out.push(<b key={k}><DocText text={t.slice(2, -2)} /></b>);
    else {
      const [, label, url] = /^\[([^\]]+)\]\(([^)\s]+)\)$/.exec(t)!;
      out.push(
        <span key={k} className="md-link" title={url}>
          {label}
        </span>,
      );
    }
    last = m.index + t.length;
  }
  if (last < text.length) out.push(<DocText key={`${key}-end`} text={text.slice(last)} />);
  return out;
}

function block(b: MdBlock, key: string): ReactNode {
  switch (b.kind) {
    case "code": {
      const diff = b.lang === "diff";
      return (
        <pre key={key} className={`md-code ${diff ? "diff" : ""}`}>
          {b.lines.map((l, j) => (
            <span key={j} className={diff ? (l.startsWith("+") ? "plus" : l.startsWith("-") ? "minus" : "") : ""}>
              {l + "\n"}
            </span>
          ))}
        </pre>
      );
    }
    case "table":
      return (
        <table key={key} className="md-table">
          <thead>
            <tr>
              {b.head.map((c, j) => (
                <th key={j}>{inline(c, `${key}h${j}`)}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {b.rows.map((r, ri) => (
              <tr key={ri}>
                {r.map((c, j) => (
                  <td key={j}>{inline(c, `${key}r${ri}c${j}`)}</td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      );
    case "list": {
      const List = b.ordered ? "ol" : "ul";
      return (
        <List key={key} className="md-list">
          {b.items.map((it, j) => (
            <li key={j}>{inline(it, `${key}i${j}`)}</li>
          ))}
        </List>
      );
    }
    case "heading":
      return heading(b, key);
    case "quote":
      return (
        <blockquote key={key} className="md-quote">
          {b.lines.map((q, j) => (
            <Fragment key={j}>
              {inline(q, `${key}q${j}`)}
              <br />
            </Fragment>
          ))}
        </blockquote>
      );
    case "para":
      return (
        <p key={key} className="md-p">
          {b.lines.map((p, j) => (
            <Fragment key={j}>
              {inline(p, `${key}p${j}`)}
              {j < b.lines.length - 1 && <br />}
            </Fragment>
          ))}
        </p>
      );
  }
}

function heading(h: { level: number; text: string }, key: string): ReactNode {
  return (
    <div key={key} className={`md-h md-h${h.level}`}>
      {inline(h.text, key)}
    </div>
  );
}

export default function Markdown({ text, fold, open = false }: { text: string; fold?: boolean; open?: boolean }) {
  const blocks = parse(text);
  if (!fold) return <div className="md">{blocks.map((b, i) => block(b, `b${i}`))}</div>;
  // A document's title (its only top heading) stays as it is; what is under it folds.
  const top = sections(blocks);
  if (top.lead.length === 0 && top.parts.length === 1) {
    return (
      <DocRefsOff>
        <div className="md">
          {heading(top.parts[0].heading, "title")}
          <Folded blocks={top.parts[0].body} open={open} prefix="t" />
        </div>
      </DocRefsOff>
    );
  }
  return (
    <DocRefsOff>
      <div className="md">
        <Folded blocks={blocks} open={open} prefix="d" />
      </div>
    </DocRefsOff>
  );
}

/** What comes before the first heading as it is, then each section folded. */
function Folded({ blocks, open, prefix }: { blocks: MdBlock[]; open: boolean; prefix: string }) {
  const { lead, parts } = sections(blocks);
  return (
    <>
      {lead.map((b, i) => block(b, `${prefix}l${i}`))}
      {parts.map((p, i) => (
        <Section key={`${prefix}s${i}`} part={p} open={open} prefix={`${prefix}s${i}`} />
      ))}
    </>
  );
}

/** A section as its heading and one line ("…" when there is more); opened, all of it, its own sections folded the same way. */
function Section({ part, open: initial, prefix }: { part: MdSection; open: boolean; prefix: string }) {
  const [open, setOpen] = useState(initial);
  const { line, more } = sectionLine(part.body);
  if (!part.body.length) return <>{heading(part.heading, `${prefix}h`)}</>;
  if (!open) {
    return (
      <div
        className="md-fold"
        role="button"
        tabIndex={0}
        title="點一下展開這一段"
        onClick={() => setOpen(true)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            setOpen(true);
          }
        }}
      >
        <div className="md-fold-head">
          <IconChevron size={12} />
          {heading(part.heading, `${prefix}h`)}
        </div>
        {line && (
          <div className="md-fold-line">
            {line}
            {more ? "…" : ""}
          </div>
        )}
      </div>
    );
  }
  return (
    <div className="md-fold open">
      <div className="md-fold-head">
        <Shut onClick={() => setOpen(false)} title="收起這一段" />
        {heading(part.heading, `${prefix}h`)}
      </div>
      <div className="md-fold-body">
        <Folded blocks={part.body} open={initial} prefix={prefix} />
      </div>
    </div>
  );
}
