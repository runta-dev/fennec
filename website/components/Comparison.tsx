import { Check, Minus, X } from 'lucide-react';
import { agents } from './agents';
import './comparison.css';

// Homepage comparison: Fennec against Cursor Cloud Agents and Codex remote
// connections, weighted toward the machines each one can use. Competitor
// cells follow their public docs as read on 2026-12-03:
// - Cursor (docs now at docs.grok.com/build/agents-window/cloud-agent, the
//   product is called Grok Build there): agents run on isolated Ubuntu VMs and
//   keep going without your computer; self-hosted workers install cursor-agent
//   on macOS, Linux or Windows; once a worker claims a chat, all of that chat
//   goes to that worker; Cursor runs the agent loop and bills plan usage.
//   Models (docs.grok.com/build/agents-window/models-and-pricing): frontier
//   models from Anthropic, Google, SpaceXSI and more; third-party models need
//   Premium or higher. The cloud agent docs describe only its own agent.
//   From the terminal (docs.grok.com/build/features/cloud-send.md), a cloud
//   agent starts with a separate `grok cloud send` command, and only after
//   source control is connected for the repository.
// - Codex (learn.chatgpt.com/docs/remote-connections): remote hosts are added
//   in the ChatGPT desktop app (macOS or Windows hosts for mobile access, SSH
//   hosts); remote access stops when the host sleeps or closes the app; you
//   switch between hosts per chat. Models (learn.chatgpt.com/codex/models,
//   /codex/model-selection): OpenAI models only.
//   Cloud (learn.chatgpt.com/codex/cloud): cloud tasks start from the web, the
//   desktop app or a separate terminal command; a plain local run stays local.
// Re-check these sources before changing a competitor cell.

type Mark = 'yes' | 'no' | 'partly';
type Cell = [mark: Mark, note?: string];
type Row = { label: string; cells: [fennec: Cell, cursor: Cell, codex: Cell] };

// Only rows where the products differ: a row every product checks says
// nothing. Labels and notes are plain words for people who do not live in a
// terminal; the competitor facts behind them are in the sources above.
const rows: Row[] = [
  { label: 'Keeps working when you close your laptop', cells: [['yes'], ['yes'], ['partly', 'Only while your computer stays on']] },
  { label: 'A computer in the cloud that never sleeps', cells: [['yes', 'Runta Cloud, or your own'], ['yes', 'Cursor’s computers'], ['no', 'You keep your own computer on']] },
  { label: 'Run the usual command, and the agent runs in the cloud', cells: [['yes', 'Nothing to migrate'], ['partly', 'A separate cloud command, after connecting your repo'], ['partly', 'A separate command for cloud tasks']] },
  { label: 'Choose models from any AI company', cells: [['yes', 'Claude, GPT, Gemini and more'], ['yes', 'Some need a higher Cursor plan'], ['no', 'OpenAI models only']] },
  { label: 'Run Codex, Claude Code and other coding agents', cells: [['yes', `${agents.length} coding agents to pick from`], ['no', 'Cursor’s own agent only'], ['no', 'Codex only']] },
  { label: 'Use the ChatGPT or Claude plan you already have', cells: [['yes'], ['no', 'Uses your Cursor plan'], ['partly', 'ChatGPT only']] },
  { label: 'Puts your spare computers to work', cells: [['yes', 'Each job goes to whichever computer is free'], ['partly', 'One computer per chat'], ['partly', 'One computer per chat']] },
];

// Most checks first, then partial, then none. Rows with the same total are
// ordered column by column (Fennec, then Cursor, then Codex), so rows whose
// marks match sit together; rows that match exactly keep the order above.
const score: Record<Mark, number> = { yes: 2, partly: 1, no: 0 };
const total = (r: Row) => r.cells.reduce((n, [m]) => n + score[m], 0);
const byColumns = (a: Row, b: Row) => {
  for (let c = 0; c < a.cells.length; c++) {
    const d = score[b.cells[c][0]] - score[a.cells[c][0]];
    if (d) return d;
  }
  return 0;
};
const sorted = rows
  .map((r, i) => ({ r, i }))
  .sort((a, b) => total(b.r) - total(a.r) || byColumns(a.r, b.r) || a.i - b.i)
  .map(x => x.r);

const products = [
  { name: 'Fennec', icon: '/fennec.svg' },
  { name: 'Cursor Cloud Agents', icon: '/icons/cursor.svg' },
  { name: 'Codex Remote', icon: '/icons/codex-color.svg' },
];

const spoken: Record<Mark, string> = { yes: 'Yes', no: 'No', partly: 'Partly' };

function MarkCell({ cell: [mark, note], own }: { cell: Cell; own: boolean }) {
  const Icon = mark === 'yes' ? Check : mark === 'no' ? X : Minus;
  return (
    <td className={own ? 'compare-own' : undefined}>
      <span className={`compare-mark is-${mark}`}><Icon size={14} strokeWidth={2.25} aria-hidden="true"/><span className="sr-only">{spoken[mark]}</span></span>
      {note && <span className="compare-note">{note}</span>}
    </td>
  );
}

export default function Comparison() {
  return (
    <>
      <div className="compare-scroll">
        <table className="compare-table">
          <caption className="sr-only">Fennec compared with Cursor Cloud Agents and Codex Remote</caption>
          <thead>
            <tr>
              <td/>
              {products.map((p, i) => (
                <th key={p.name} scope="col" className={i === 0 ? 'compare-own' : undefined}>
                  <span className="compare-product"><img src={p.icon} width="20" height="20" alt=""/>{p.name}</span>
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {sorted.map(r => (
              <tr key={r.label}>
                <th scope="row">{r.label}</th>
                {r.cells.map((c, i) => <MarkCell key={i} cell={c} own={i === 0}/>)}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}
