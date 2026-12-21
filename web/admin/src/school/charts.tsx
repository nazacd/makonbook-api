import type { ReactNode } from 'react';

import { lang, num as fmt, t } from '../i18n';
import { cap, weekdayName } from '../lib/dates';
import { topRounded, useTip, useWidth } from '../results/charts';

// The school statistics' charts (spec 38), drawn by hand like the SAT
// results' (src/results/charts.tsx, whose tooltip, card and styles they
// share): thin columns with 4px rounded data ends square at the baseline, a
// 2px gap between touching marks, a hairline grid, one axis, a legend for
// two or more series, a tooltip on hover and focus, and a table beside
// every chart (ChartCard). The colours are --sch-* in styles.css, checked
// with the dataviz validator in both themes.

export type Series = { key: string; label: string; color: string };

export type Group = {
  key: string;
  /** Under the column: one or two lines. */
  tick: [string, string?];
  /** The tooltip's heading. */
  title: string;
  /** By series key; null draws nothing (a month still to come). */
  values: Record<string, number | null>;
};

/** A figure as the panel's language writes it, to one decimal at most. */
export const num = (n: number) => fmt(n, { maximumFractionDigits: 1 });
export const pct = (part: number, whole: number) => (whole > 0 ? Math.round((part / whole) * 100) : 0);

/** Round axis steps for any size: 0, 5, 10… or 0, 200, 400… */
export function niceTicks(max: number): number[] {
  if (max <= 0) return [0, 1];
  const raw = max / 4;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = ([1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? 10 * mag) || 1;
  const top = Math.ceil(max / step - 1e-9) * step;
  const out = [];
  for (let v = 0; v <= top + 1e-9; v += step) out.push(Math.round(v * 100) / 100);
  return out;
}

/** An axis figure: 950, 1.5k, 12k (the axis has room for four or five characters). */
const short = (n: number) => (n >= 10000 ? t('{n}k', { n: fmt(Math.round(n / 1000)) }) : n >= 1000 ? t('{n}k', { n: fmt(Math.round(n / 100) / 10) }) : num(n));

/**
 * A weekday on its own, Monday = 0 (HolliHop's and the support hours'
 * count), with a capital: the timetable's rows and the hours' days.
 */
export const weekday = (i: number, style: 'long' | 'short' = 'long') => cap(weekdayName(i + 1, style));

/** Words quoted as the language quotes them: “…” in English, «…» in Russian and Uzbek. */
export const quoted = (s: string) => (lang() === 'en' ? `“${s}”` : `«${s}»`);

export function Legend({ series }: { series: Series[] }) {
  return (
    <div className="sat-legend">
      {series.map((s) => (
        <span key={s.key}>
          <i style={{ background: s.color }} aria-hidden />
          {s.label}
        </span>
      ))}
    </div>
  );
}

/**
 * Columns by group: side by side (grouped, this year beside the last) or
 * one on another (stacked; with share, each column out of 100 %).
 */
export function ColumnChart({
  groups,
  series,
  stacked = false,
  share = false,
  height = 220,
  label,
  total,
  format = num,
}: {
  groups: Group[];
  series: Series[];
  stacked?: boolean;
  share?: boolean;
  height?: number;
  label: string;
  /** A stacked column's total in the tooltip: what it counts ("came"); "in all" without. */
  total?: string;
  /** A value in the tooltip, with its unit when it has one ("12 hours"). */
  format?: (v: number) => string;
}) {
  const [wrap, width] = useWidth();
  const tip = useTip();
  const totals = groups.map((g) => series.reduce((n, s) => n + (g.values[s.key] ?? 0), 0));
  const shown = (g: Group, k: string, i: number) => {
    const v = g.values[k] ?? 0;
    return share ? (totals[i] ? (v / totals[i]!) * 100 : 0) : v;
  };
  const max = share ? 100 : stacked ? Math.max(0, ...totals) : Math.max(0, ...groups.flatMap((g) => series.map((s) => g.values[s.key] ?? 0)));
  const ticks = share ? [0, 25, 50, 75, 100] : niceTicks(max);
  const top = ticks.at(-1) || 1;
  const left = 38;
  const right = 4;
  const capRoom = 18;
  const bottom = groups.some((g) => g.tick[1]) ? 36 : 22;
  const plotH = height - bottom - capRoom;
  const band = groups.length ? (width - left - right) / groups.length : 0;
  const n = stacked ? 1 : series.length;
  const barW = Math.max(2, Math.min(stacked ? 26 : 16, ((band * 0.72) - 2 * (n - 1)) / n));
  const y = (v: number) => capRoom + plotH - (v / top) * plotH;
  const skip = band < 34 ? Math.ceil(34 / Math.max(band, 1)) : 1;
  // One figure on the chart: the tallest column of the first series (or stack).
  const firstVals = groups.map((g, i) => (stacked ? (share ? 0 : totals[i]!) : (g.values[series[0]!.key] ?? -1)));
  const peak = share ? -1 : firstVals.indexOf(Math.max(...firstVals));

  const show = (mark: Element, i: number, cx: number, cy: number) => {
    const g = groups[i];
    if (!g) return;
    const lines = series
      .filter((s) => g.values[s.key] !== null && g.values[s.key] !== undefined)
      .map((s) => {
        const v = g.values[s.key] ?? 0;
        const extra = stacked ? ` (${pct(v, totals[i] ?? 0)} %)` : '';
        return { key: s.key, value: `${format(v)}${extra}`, label: s.label, color: s.color };
      });
    if (stacked) lines.unshift({ key: 'total', value: format(totals[i] ?? 0), label: total || t('in all'), color: '' });
    tip.at(mark, cx, cy, g.title, lines.map((l) => (l.color ? l : { key: l.key, value: l.value, label: l.label })));
  };

  return (
    <div className="sat-chart">
      <div ref={wrap}>
        {width > 0 && (
          <svg width={width} height={height} role="img" aria-label={label} onPointerLeave={tip.hide}>
            {ticks.map((v) => (
              <g key={v}>
                <line x1={left} x2={width - right} y1={y(v)} y2={y(v)} className={v === 0 ? 'sat-axis' : 'sat-grid'} />
                <text x={left - 8} y={y(v)} dy="0.32em" textAnchor="end" className="sat-tick">
                  {share ? `${v}%` : short(v)}
                </text>
              </g>
            ))}
            {groups.map((g, i) => {
              const cx = left + band * i + band / 2;
              const marks: ReactNode[] = [];
              if (stacked) {
                const x = cx - barW / 2;
                let base = 0;
                const parts = series.filter((s) => (g.values[s.key] ?? 0) > 0);
                parts.forEach((s, k) => {
                  const v = shown(g, s.key, i);
                  const y0 = y(base) - (k > 0 ? 2 : 0);
                  const y1 = y(base + v);
                  base += v;
                  const h = Math.max(0, y0 - y1);
                  marks.push(
                    k === parts.length - 1 ? (
                      <path key={s.key} d={topRounded(x, y1, barW, h)} fill={s.color} />
                    ) : (
                      <rect key={s.key} x={x} y={y1} width={barW} height={h} fill={s.color} />
                    ),
                  );
                });
              } else {
                const whole = n * barW + 2 * (n - 1);
                series.forEach((s, k) => {
                  const v = g.values[s.key];
                  if (v === null || v === undefined || v <= 0) return;
                  const x = cx - whole / 2 + k * (barW + 2);
                  marks.push(<path key={s.key} d={topRounded(x, y(v), barW, y(0) - y(v))} fill={s.color} />);
                });
              }
              const peakV = stacked ? totals[i]! : (g.values[series[0]!.key] ?? 0);
              const peakX = stacked ? cx : cx - (n * barW + 2 * (n - 1)) / 2 + barW / 2;
              return (
                <g key={g.key}>
                  {marks}
                  {i === peak && peakV > 0 && (
                    <text x={peakX} y={y(peakV) - 6} textAnchor="middle" className="sat-value">
                      {short(Math.round(peakV))}
                    </text>
                  )}
                  {i % skip === 0 && (
                    <text x={cx} y={height - bottom + 16} textAnchor="middle" className="sat-tick">
                      <tspan>{g.tick[0]}</tspan>
                      {g.tick[1] && (
                        <tspan x={cx} dy={14} className="sat-tick-2">
                          {g.tick[1]}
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
                    aria-label={`${g.title}: ${series.map((s) => `${s.label} ${typeof g.values[s.key] === 'number' ? format(g.values[s.key]!) : t('none')}`).join(', ')}`}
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

/** A horizontal bar on a scale where `max` fills the track, its figure beside it. */
export function Bar({ value, max, color = 'var(--sch-this)', label, after }: { value: number; max: number; color?: string; label: string; after?: ReactNode }) {
  return (
    <span className="sat-bar" role="img" aria-label={`${label}: ${num(value)}`}>
      <span className="sat-bar-fill" style={{ width: `${max > 0 ? Math.max((value / max) * 100, value > 0 ? 1 : 0) : 0}%` }}>
        <span style={{ flexGrow: 1, background: color, borderRadius: '0 4px 4px 0' }} />
      </span>
      <b className="sat-bar-value">{num(value)}</b>
      {after}
    </span>
  );
}

export type Cell = { row: number; col: number; value: number; title: string; lines: string[] };

/** A grid of cells shaded from the card to the colour by value (one hue, light to dark). */
export function Heatmap({ rows, cols, cells, label }: { rows: string[]; cols: string[]; cells: Cell[]; label: string }) {
  const tip = useTip();
  const max = Math.max(1, ...cells.map((c) => c.value));
  const at = new Map(cells.map((c) => [`${c.row}:${c.col}`, c]));
  const show = (el: Element, c: Cell, x: number, y: number) =>
    tip.at(el, x, y, c.title, c.lines.map((l, i) => ({ key: String(i), value: '', label: l })));
  return (
    <div className="sat-chart">
      <div className="sch-heat" role="img" aria-label={label} style={{ gridTemplateColumns: `auto repeat(${cols.length}, minmax(22px, 1fr))` }} onPointerLeave={tip.hide}>
        <span />
        {cols.map((c) => (
          <span key={c} className="sch-heat-col">
            {c}
          </span>
        ))}
        {rows.map((r, ri) => (
          <div key={r} className="sch-heat-row">
            <span className="sch-heat-name">{r}</span>
            {cols.map((_, ci) => {
              const c = at.get(`${ri}:${ci}`);
              const v = c?.value ?? 0;
              // Five steps of one hue, the empty cells the inset colour.
              const step = v === 0 ? 0 : Math.min(5, Math.ceil((v / max) * 5));
              return (
                <span
                  key={ci}
                  className={`sch-cell s${step}`}
                  tabIndex={c ? 0 : -1}
                  aria-label={c ? `${c.title}: ${c.lines.join(', ')}` : undefined}
                  onPointerMove={c ? (e) => show(e.currentTarget, c, e.clientX, e.clientY) : undefined}
                  onFocus={
                    c
                      ? (e) => {
                          const b = e.currentTarget.getBoundingClientRect();
                          show(e.currentTarget, c, b.left + b.width / 2, b.top);
                        }
                      : undefined
                  }
                  onBlur={tip.hide}
                >
                  {v > 0 ? v : ''}
                </span>
              );
            })}
          </div>
        ))}
      </div>
      <div className="sch-heat-key" aria-hidden>
        <span>{t('Fewer')}</span>
        {[1, 2, 3, 4, 5].map((s) => (
          <i key={s} className={`sch-cell s${s}`} />
        ))}
        <span>{t('More|scale')}</span>
      </div>
      {tip.view}
    </div>
  );
}
