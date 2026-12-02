"use client";
import { useState } from "react";
import { Check, ChevronDown, Hand, ShieldAlert, ShieldCheck } from "lucide-react";
import "./permission-showcase.css";

type ModeId = "ask" | "auto" | "full";

function ShieldTerminalIcon() {
  return (
    <svg className="perm-custom-icon" viewBox="0 0 20 20" fill="none" aria-hidden="true">
      <path d="M10 2.2 16.5 5v4.6c0 4-2.7 7.1-6.5 8.2-3.8-1.1-6.5-4.2-6.5-8.2V5L10 2.2Z" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round"/>
      <path d="m7.3 8.1 2.1 1.7-2.1 1.7M10.4 12.1h2.4" stroke="currentColor" strokeWidth="1.45" strokeLinecap="round" strokeLinejoin="round"/>
    </svg>
  );
}

const modes: { id: ModeId; label: string; desc: string; danger?: boolean }[] = [
  { id: "ask", label: "Ask for approval", desc: "Always ask to edit external files and use the internet" },
  { id: "auto", label: "Approve for me", desc: "Only ask for actions detected as potentially unsafe" },
  { id: "full", label: "Full access", desc: "Unrestricted access to the internet and any file on your computer", danger: true },
];

function ModeIcon({ id }: { id: ModeId }) {
  if (id === "ask") return <Hand size={17} strokeWidth={1.65}/>;
  if (id === "full") return <ShieldAlert size={17} strokeWidth={1.65}/>;
  return <ShieldTerminalIcon/>;
}

export default function PermissionShowcase() {
  const [selected, setSelected] = useState<ModeId>("auto");
  const current = modes.find(m => m.id === selected)!;

  const cycle = () => {
    const idx = modes.findIndex(m => m.id === selected);
    setSelected(modes[(idx + 1) % modes.length].id);
  };

  return (
    <figure className="permission-showcase" aria-label="Permission mode selector">
      <div className="perm-bar">
        <div className="perm-bar-label">
          <ShieldCheck size={17} strokeWidth={1.6}/>
          <span>Permission mode</span>
        </div>
        <button
          type="button"
          className={"perm-select" + (current.danger ? " is-danger" : "")}
          onClick={cycle}
          aria-label={"Permission mode: " + current.label}
        >
          <ModeIcon id={current.id}/>
          <span>{current.label}</span>
          <ChevronDown size={14} strokeWidth={1.75} className="perm-chevron"/>
        </button>
      </div>

      <div className="perm-menu" role="radiogroup" aria-label="How should agent actions be approved?">
        <div className="perm-menu-title">How should agent actions be approved?</div>
        {modes.map(mode => {
          const active = mode.id === selected;
          return (
            <button
              key={mode.id}
              type="button"
              role="radio"
              aria-checked={active}
              className={"perm-option" + (active ? " active" : "") + (mode.danger ? " danger" : "")}
              onClick={() => setSelected(mode.id)}
            >
              <span className="perm-option-icon"><ModeIcon id={mode.id}/></span>
              <span className="perm-option-copy">
                <strong>{mode.label}</strong>
                <small>{mode.desc}</small>
              </span>
              <span className="perm-option-check" aria-hidden="true">
                {active && <Check size={16} strokeWidth={2}/>}
              </span>
            </button>
          );
        })}
      </div>
    </figure>
  );
}
