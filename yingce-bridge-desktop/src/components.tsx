import { Check, Minus, Plus } from "lucide-react";
import type { ReactNode } from "react";

export function BrandMark() {
    return (
        <span className="brand-mark" aria-hidden="true">
            <svg width="22" height="22" viewBox="0 0 64 64" fill="none">
                <path d="M49 17a22 22 0 1 0 0 30M31 32h20v22" stroke="currentColor" strokeWidth="9" strokeLinejoin="round" />
            </svg>
        </span>
    );
}

export function Switch({
    checked,
    onChange,
    label,
    ariaLabel,
    id,
}: {
    checked: boolean;
    onChange: (next: boolean) => void;
    label?: string;
    ariaLabel?: string;
    id?: string;
}) {
    return (
        <button
            id={id}
            type="button"
            role="switch"
            aria-checked={checked}
            aria-label={label ? undefined : ariaLabel}
            className={`switch-wrap ${label ? "with-label" : ""}`}
            onClick={() => onChange(!checked)}
        >
            <span className={`switch ${checked ? "checked" : ""}`} aria-hidden="true" />
            {label ? <span className="switch-text">{label}</span> : null}
        </button>
    );
}

export function ModeCard({
    active,
    icon,
    title,
    badge,
    badgeTone = "default",
    description,
    onClick,
}: {
    active: boolean;
    icon: ReactNode;
    title: string;
    badge: string;
    badgeTone?: "ok" | "info" | "warn" | "default";
    description: string;
    onClick: () => void;
}) {
    return (
        <button type="button" role="radio" aria-checked={active} className={`mode-card ${active ? "active" : ""}`} onClick={onClick}>
            <div className="mode-card-top">
                <span className="mode-icon">{icon}</span>
                <div className="row" style={{ gap: 6 }}>
                    <span className={`tag ${badgeTone === "default" ? "" : badgeTone}`}>{badge}</span>
                    {active ? <Check size={14} strokeWidth={2.5} aria-hidden="true" /> : null}
                </div>
            </div>
            <div className="mode-title">{title}</div>
            <div className="mode-desc">{description}</div>
        </button>
    );
}

export function TimeoutStepper({ value, onChange }: { value: number; onChange: (next: number) => void }) {
    const presets = [30, 60, 120, 300, 600];
    const clamp = (n: number) => Math.max(10, Math.min(600, n));
    return (
        <div className="row" style={{ gap: 8 }}>
            <div className="pill-group" role="group" aria-label="超时快捷预设">
                {presets.map((sec) => (
                    <button key={sec} type="button" className={`pill-btn ${value === sec ? "active" : ""}`} onClick={() => onChange(sec)}>
                        {sec < 60 ? `${sec}s` : `${sec / 60}m`}
                    </button>
                ))}
            </div>
            <div className="stepper" role="group" aria-label="超时秒数">
                <button type="button" className="stepper-btn" aria-label="减少超时" disabled={value <= 10} onClick={() => onChange(clamp(value - 15))}>
                    <Minus size={13} />
                </button>
                <span className="stepper-val">{value}s</span>
                <button type="button" className="stepper-btn" aria-label="增加超时" disabled={value >= 600} onClick={() => onChange(clamp(value + 15))}>
                    <Plus size={13} />
                </button>
            </div>
        </div>
    );
}

export function EmptyBox({ icon, title, description }: { icon: ReactNode; title: string; description: string }) {
    return (
        <div className="empty-box">
            {icon}
            <strong>{title}</strong>
            <span>{description}</span>
        </div>
    );
}
