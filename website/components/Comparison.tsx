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
// - Codex (learn.chatgpt.com/docs/remote-connections): remote hosts are added
//   in the ChatGPT desktop app (macOS or Windows hosts for mobile access, SSH
//   hosts); remote access stops when the host sleeps or closes the app; you
//   switch between hosts per chat.
// Re-check these sources before changing a competitor cell.

type Mark = 'yes' | 'no' | 'partly';
type Cell = [mark: Mark, note?: string];
type Row = { label: string; key?: boolean; cells: [fennec: Cell, cursor: Cell, codex: Cell] };

// Only rows where the products differ: a row every product checks says
// nothing. key rows are the ones the page leads with (durable sessions,
// spare machines) and are highlighted.
const rows: Row[] = [
  { label: 'Durable, persistent sessions', key: true, cells: [['yes', 'Keep running with your laptop closed'], ['yes'], ['partly', 'Only if the host stays on']] },
  { label: 'Always-on cloud computer', cells: [['yes', 'Runta Cloud or your own server'], ['yes', 'Cursor-hosted Ubuntu VMs'], ['no', 'Runs on a computer you keep awake']] },
  { label: 'Your existing model plan', cells: [['yes', 'Provider plan or API key'], ['no', 'Uses Cursor plan usage'], ['partly', 'ChatGPT plan']] },
  { label: 'Spreads one session across your spare machines', key: true, cells: [['yes', 'Jobs go to whichever machine is free'], ['no', 'One worker per chat'], ['no', 'One host per chat']] },
  { label: 'Codex, Claude Code, Antigravity and more', cells: [['yes', `${agents.length} agents, including Cursor CLI`], ['no', "Cursor's own agent"], ['no', 'Codex only']] },
];

// Most checks first, then partial, then none; ties keep the order above.
const score: Record<Mark, number> = { yes: 2, partly: 1, no: 0 };
const sorted = rows
  .map((r, i) => ({ r, i, s: r.cells.reduce((n, [m]) => n + score[m], 0) }))
  .sort((a, b) => b.s - a.s || a.i - b.i)
  .map(x => x.r);

const products = [
  { name: 'Fennec', icon: '/fennec.svg' },
  { name: 'Cursor Cloud Agents', icon: '/icons/cursor.svg' },
  { name: 'Codex remote', icon: '/icons/codex-color.svg' },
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
          <caption className="sr-only">Fennec compared with Cursor Cloud Agents and Codex remote</caption>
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
              <tr key={r.label} className={r.key ? 'compare-key' : undefined}>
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
