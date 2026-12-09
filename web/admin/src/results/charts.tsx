import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';

import type { SatSubject } from '../api/hooks';
import { SUBJECT } from './common';

// The statistics' charts, drawn by hand (the panel has no chart library):
// thin marks, 4px rounded data ends square at the baseline, a 2px gap in the
// card's colour between touching segments, hairline grid. Math and Reading
// and Writing keep their colours everywhere (--sat-math, --sat-english,
// checked for colour blindness in both themes). Every chart has a table
// beside it (ChartCard's toggle) and a tooltip on hover and focus.

export const SUBJECTS: SatSubject[] = ['math', 'english'];
export const fill = (s: SatSubject) => `var(--sat-${s})`;

export function Legend({ subjects = SUBJECTS }: { subjects?: SatSubject[] }) {
  return (
    <div className="sat-legend">
      {subjects.map((s) => (
        <span key={s}>
          <i style={{ background: fill(s) }} aria-hidden />
          {SUBJECT[s]}
        </span>
      ))}
    </div>
  );
}

/** A card holding a chart, with a switch to the same figures as a table. */
export function ChartCard({ title, sub, legend, table, children }: { title: string; sub?: ReactNode; legend?: ReactNode; table: ReactNode; children: ReactNode }) {
  const [asTable, setAsTable] = useState(false);
  return (
    <section className="card sat-card">
      <div className="sat-card-head">
        <div>
          <h2>{title}</h2>
          {sub && <p className="small muted">{sub}</p>}
        </div>
        <div className="seg" role="group" aria-label={`${title}: show as`}>
          <button type="button" className={asTable ? '' : 'on'} aria-pressed={!asTable} onClick={() => setAsTable(false)}>
            Chart
          </button>
          <button type="button" className={asTable ? 'on' : ''} aria-pressed={asTable} onClick={() => setAsTable(true)}>
            Table
          </button>
        </div>
      </div>
      {!asTable && legend}
      {asTable ? <div className="sat-table">{table}</div> : children}
    </section>
  );
}

// ---- The tooltip ----

type TipLine = { key: string; value: string; label: string; color?: string };
type TipState = { x: number; y: number; title: string; lines: TipLine[] } | null;

/** Room either side of the tooltip's middle, so it stays inside the chart. */
const TIP_HALF = 100;

/** One tooltip per chart (inside its .sat-chart), placed by the pointer or the focused mark. */
function useTip() {
  const [tip, setTip] = useState<TipState>(null);
  const at = (mark: Element, clientX: number, clientY: number, title: string, lines: TipLine[]) => {
    const r = mark.closest('.sat-chart')?.getBoundingClientRect();
    if (!r) return;
    const x = Math.min(Math.max(clientX - r.left, TIP_HALF), Math.max(TIP_HALF, r.width - TIP_HALF));
    setTip({ x, y: clientY - r.top, title, lines });
  };
  const view = tip && (
    <div className="sat-tip" role="status" style={{ left: tip.x, top: tip.y }}>
      <div className="sat-tip-title">{tip.title}</div>
      {tip.lines.map((l) => (
        <div key={l.key} className="sat-tip-line">
          {l.color && <i style={{ background: l.color }} aria-hidden />}
          <b>{l.value}</b>
          <span>{l.label}</span>
        </div>
      ))}
    </div>
  );
  return { at, hide: () => setTip(null), view };
}

/** The width the chart has, followed as the window changes. */
function useWidth() {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    setWidth(el.clientWidth);
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}

/** Round axis steps for small counts: 0, 2, 4… or 0, 5, 10… */
function niceTicks(max: number): number[] {
  if (max <= 0) return [0, 1];
  const steps = [1, 2, 5, 10, 20, 25, 50, 100, 200, 250, 500, 1000];
  const step = steps.find((s) => max / s <= 4) ?? Math.ceil(max / 4);
  const top = Math.ceil(max / step) * step;
  const out = [];
  for (let v = 0; v <= top; v += step) out.push(v);
  return out;
}

/** A rectangle with its top corners rounded (a column's data end). */
function topRounded(x: number, y: number, w: number, h: number, r = 4) {
  const k = Math.min(r, h, w / 2);
  return `M${x},${y + h}V${y + k}Q${x},${y} ${x + k},${y}H${x + w - k}Q${x + w},${y} ${x + w},${y + k}V${y + h}Z`;
}

export type Column = {
  key: string;
  /** Under the column: one or two lines. */
  tick: [string, string?];
  /** The tooltip's heading. */
  title: string;
  values: Partial<Record<SatSubject, number>>;
};

/**
 * Columns, stacked by subject (Math at the baseline). With `every`, each
 * column's figure sits on its cap and there is no axis; otherwise an axis of
 * round steps and the tallest column labelled.
 */
export function Columns({ columns, subjects = SUBJECTS, height = 200, every = false, label }: { columns: Column[]; subjects?: SatSubject[]; height?: number; every?: boolean; label: string }) {
  const [wrap, width] = useWidth();
  const tip = useTip();
  const totals = columns.map((c) => subjects.reduce((n, s) => n + (c.values[s] ?? 0), 0));
  const ticks = every ? [0, Math.max(1, ...totals)] : niceTicks(Math.max(0, ...totals));
  const top = ticks.at(-1) ?? 1;
  const left = every ? 4 : 30;
  const right = 4;
  const capRoom = 18;
  const bottom = columns.some((c) => c.tick[1]) ? 36 : 22;
  const plotH = height - bottom - capRoom;
  const band = columns.length ? (width - left - right) / columns.length : 0;
  const colW = Math.max(2, Math.min(24, band * 0.62));
  const y = (v: number) => capRoom + plotH - (v / top) * plotH;
  const maxAt = totals.indexOf(Math.max(...totals));
  const skip = band < 30 ? Math.ceil(30 / Math.max(band, 1)) : 1;

  const show = (mark: Element, i: number, cx: number, cy: number) => {
    const c = columns[i];
    if (!c) return;
    tip.at(
      mark,
      cx,
      cy,
      c.title,
      subjects.map((s) => ({ key: s, value: String(c.values[s] ?? 0), label: SUBJECT[s], color: fill(s) })),
    );
  };

  return (
    <div className="sat-chart">
      <div ref={wrap}>
        {width > 0 && (
          <svg width={width} height={height} role="img" aria-label={label} onPointerLeave={tip.hide}>
            {!every &&
              ticks.map((t) => (
                <g key={t}>
                  <line x1={left} x2={width - right} y1={y(t)} y2={y(t)} className={t === 0 ? 'sat-axis' : 'sat-grid'} />
                  <text x={left - 8} y={y(t)} dy="0.32em" textAnchor="end" className="sat-tick">
                    {t}
                  </text>
                </g>
              ))}
            {every && <line x1={left} x2={width - right} y1={y(0)} y2={y(0)} className="sat-axis" />}
            {columns.map((c, i) => {
              const cx = left + band * i + band / 2;
              const x = cx - colW / 2;
              let base = 0;
              const parts = subjects.filter((s) => (c.values[s] ?? 0) > 0);
              return (
                <g key={c.key}>
                  {parts.map((s, k) => {
                    const v = c.values[s] ?? 0;
                    const y0 = y(base) - (k > 0 ? 2 : 0);
                    const y1 = y(base + v);
                    base += v;
                    const h = Math.max(0, y0 - y1);
                    return k === parts.length - 1 ? (
                      <path key={s} d={topRounded(x, y1, colW, h)} fill={fill(s)} />
                    ) : (
                      <rect key={s} x={x} y={y1} width={colW} height={h} fill={fill(s)} />
                    );
                  })}
                  {(every || i === maxAt) && (
                    <text x={cx} y={y(totals[i] ?? 0) - 6} textAnchor="middle" className="sat-value">
                      {totals[i]}
                    </text>
                  )}
                  {i % skip === 0 && (
                    <text x={cx} y={height - bottom + 16} textAnchor="middle" className="sat-tick">
                      <tspan>{c.tick[0]}</tspan>
                      {c.tick[1] && (
                        <tspan x={cx} dy={14} className="sat-tick-2">
                          {c.tick[1]}
                        </tspan>
                      )}
                    </text>
                  )}
                  <rect
                    className="sat-hit"
                    x={left + band * i}
                    y={0}
                    width={band}
                    height={height - bottom}
                    tabIndex={0}
                    aria-label={`${c.title}: ${subjects.map((s) => `${SUBJECT[s]} ${c.values[s] ?? 0}`).join(', ')}`}
                    onPointerMove={(e) => show(e.currentTarget, i, e.clientX, e.clientY)}
                    onFocus={(e) => {
                      const r = e.currentTarget.getBoundingClientRect();
                      show(e.currentTarget, i, r.left + r.width / 2, r.top + r.height / 2);
                    }}
                    onBlur={tip.hide}
                  />
                </g>
              );
            })}
          </svg>
        )}
      </div>
      {tip.view}
    </div>
  );
}

/** A horizontal bar, stacked by subject, on a scale where `max` fills the track. */
export function StackBar({ values, max, title }: { values: Partial<Record<SatSubject, number>>; max: number; title: string }) {
  const parts = SUBJECTS.filter((s) => (values[s] ?? 0) > 0);
  const total = parts.reduce((n, s) => n + (values[s] ?? 0), 0);
  return (
    <span className="sat-bar" role="img" aria-label={`${title}: ${parts.map((s) => `${SUBJECT[s]} ${values[s]}`).join(', ') || 'none'}`}>
      <span className="sat-bar-fill" style={{ width: `${max > 0 ? (total / max) * 100 : 0}%` }}>
        {parts.map((s) => (
          <span key={s} style={{ flexGrow: values[s], background: fill(s) }} title={`${SUBJECT[s]}: ${values[s]}`} />
        ))}
      </span>
      <b className="sat-bar-value">{total}</b>
    </span>
  );
}

/** Counted per sitting, as small columns; the latest sitting in the accent. */
export function Spark({ values, dates }: { values: number[]; dates: string[] }) {
  const w = 96;
  const h = 24;
  const n = values.length;
  if (n === 0) return null;
  const band = w / n;
  const cw = Math.max(1.5, Math.min(6, band - 1.5));
  const max = Math.max(1, ...values);
  return (
    <svg className="sat-spark" width={w} height={h} viewBox={`0 0 ${w} ${h}`} aria-hidden>
      <line x1={0} x2={w} y1={h - 0.5} y2={h - 0.5} className="sat-grid" />
      {values.map((v, i) =>
        v > 0 ? (
          <rect key={i} x={band * i + (band - cw) / 2} y={h - 1 - (v / max) * (h - 3)} width={cw} height={(v / max) * (h - 3)} rx={1} className={i === n - 1 ? 'sat-spark-now' : 'sat-spark-mark'}>
            <title>{`${dates[i] ?? ''}: ${v}`}</title>
          </rect>
        ) : null,
      )}
    </svg>
  );
}
