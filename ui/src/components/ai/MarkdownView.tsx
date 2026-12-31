import { Fragment, memo, type ReactNode } from "react";

function renderInline(text: string): ReactNode[] {
  const parts: ReactNode[] = [];
  const pattern = /(`[^`]+`|\*\*[^*]+\*\*|\[([^\]]+)\]\((https?:\/\/[^\s<>]+?)\)|https?:\/\/[^\s<>`]+)/gi;
  let lastIndex = 0;
  let match: RegExpExecArray | null;
  let key = 0;

  while ((match = pattern.exec(text)) !== null) {
    if (match.index > lastIndex) {
      parts.push(text.slice(lastIndex, match.index));
    }
    const token = match[0];
    if (token.startsWith("`") && token.endsWith("`")) {
      parts.push(
        <code key={key++} className="rounded bg-[var(--sidebar)] px-1 py-0.5">
          {token.slice(1, -1)}
        </code>,
      );
    } else if (token.startsWith("**") && token.endsWith("**")) {
      parts.push(<strong key={key++}>{token.slice(2, -2)}</strong>);
    } else {
      const href = match[3] ?? token.replace(/[.,!?;:)]+$/g, "");
      try {
        const url = new URL(href);
        if (url.protocol !== "https:" && url.protocol !== "http:") throw new Error();
        parts.push(<a key={key++} href={href} rel="noopener noreferrer" target="_blank" className="underline [overflow-wrap:anywhere]">{match[2] ?? href}</a>);
        if (!match[3]) parts.push(token.slice(href.length));
      } catch {
        parts.push(token);
      }
    }
    lastIndex = pattern.lastIndex;
  }
  if (lastIndex < text.length) {
    parts.push(text.slice(lastIndex));
  }
  return parts;
}

// A GitHub-style table: a | header | row, a |---| rule under it, then | body | rows. Models answer ERP
// questions (unpaid invoices, stock) with these, so they must not show as raw pipes.
const TABLE_ROW = /\|/;
const TABLE_RULE = /^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/;
const isTableStart = (lines: string[], i: number) => TABLE_ROW.test(lines[i]) && TABLE_ROW.test(lines[i + 1] ?? "") && TABLE_RULE.test(lines[i + 1]);
const tableCells = (row: string) => row.trim().replace(/^\|/, "").replace(/\|$/, "").split("|").map((c) => c.trim());

interface MdBlock {
  src: string;
  render: () => ReactNode;
}

const MdBlockView = memo(
  function MdBlockView({ block }: { block: MdBlock }) {
    return block.render();
  },
  (a, b) => a.block.src === b.block.src,
);

export function MarkdownView({ content }: { content: string }) {
  const lines = content.replace(/\r\n/g, "\n").split("\n");
  const blocks: MdBlock[] = [];
  let i = 0;
  let start = 0;
  // Rendering is deferred: a block whose source text did not change is never rendered again.
  const add = (render: () => ReactNode) => blocks.push({ src: lines.slice(start, i).join("\n"), render });

  while (i < lines.length) {
    start = i;
    const line = lines[i];
    if (line.startsWith("```")) {
      const codeLines: string[] = [];
      i++;
      while (i < lines.length && !lines[i].startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      i++;
      add(() => (
        <pre>
          <code>{codeLines.join("\n")}</code>
        </pre>
      ));
      continue;
    }

    if (/^#{1,3}\s+/.test(line)) {
      const text = line.replace(/^#{1,3}\s+/, "");
      i++;
      add(() => (
        <p className="my-1 font-bold">{renderInline(text)}</p>
      ));
      continue;
    }

    if (isTableStart(lines, i)) {
      const head = tableCells(line);
      const rows: string[][] = [];
      i += 2;
      while (i < lines.length && TABLE_ROW.test(lines[i])) {
        const cells = tableCells(lines[i]);
        if (cells.length !== head.length) break;
        rows.push(cells);
        i++;
      }
      add(() => (
        <div className="my-1 max-w-full overflow-x-auto">
          <table className="cl-table">
            <thead>
              <tr>
                {head.map((cell, idx) => (
                  <th key={idx}>{renderInline(cell)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, r) => (
                <tr key={r}>
                  {head.map((_, c) => (
                    <td key={c}>{renderInline(row[c] ?? "")}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ));
      continue;
    }

    if (/^[-*•]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^[-*•]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^[-*•]\s+/, ""));
        i++;
      }
      add(() => (
        <ul className="my-1 list-disc space-y-0.5 pl-5">
          {items.map((item, idx) => (
            <li key={idx}>{renderInline(item)}</li>
          ))}
        </ul>
      ));
      continue;
    }

    if (/^\d+\.\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\d+\.\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\d+\.\s+/, ""));
        i++;
      }
      add(() => (
        <ol className="my-1 list-decimal space-y-0.5 pl-5">
          {items.map((item, idx) => (
            <li key={idx}>{renderInline(item)}</li>
          ))}
        </ol>
      ));
      continue;
    }

    if (line.trim() === "") {
      i++;
      continue;
    }

    const paraLines: string[] = [line];
    i++;
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !lines[i].startsWith("```") &&
      !/^#{1,3}\s+/.test(lines[i]) &&
      !isTableStart(lines, i) &&
      !/^[-*•]\s+/.test(lines[i]) &&
      !/^\d+\.\s+/.test(lines[i])
    ) {
      paraLines.push(lines[i]);
      i++;
    }
    add(() => (
      <p className="my-1">
        {paraLines.map((pl, idx) => (
          <Fragment key={idx}>
            {idx > 0 ? <br /> : null}
            {renderInline(pl)}
          </Fragment>
        ))}
      </p>
    ));
  }

  return (
    <div className="cl-md text-sm leading-relaxed">
      {blocks.map((block, idx) => (
        <MdBlockView key={idx} block={block} />
      ))}
    </div>
  );
}
