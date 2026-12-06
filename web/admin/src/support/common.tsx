import { Star } from 'lucide-react';
import { useState } from 'react';

import type { SupportSession, SupportWindow } from '../api/hooks';
import { clock, dateTime } from '../lib/dates';

// Words and small pieces the support lessons' pages share (spec 36).

export const SUBJECT: Record<'english' | 'math', string> = { english: 'Reading and Writing', math: 'Math' };
export const DAYS = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

export const subjectsText = (s: string[]) => (s.length === 0 || s.length === 2 ? 'Both subjects' : s.map((x) => SUBJECT[x as 'english' | 'math']).join(', '));

/** "Wed, 9 Dec 2026, 15:00 to 16:00". */
export const sessionWhen = (s: Pick<SupportSession, 'starts_at' | 'ends_at'>) => `${dateTime(s.starts_at)} to ${clock(s.ends_at)}`;

export function SessionChip({ s, now }: { s: SupportSession; now: number }) {
  if (s.status === 'cancelled') return <span className="chip danger">Cancelled</span>;
  if (s.status === 'done') return <span className="chip success">Held</span>;
  if (now >= Date.parse(s.ends_at)) return <span className="chip warning">Not closed</span>;
  if (now >= Date.parse(s.starts_at)) return <span className="chip accent">On now</span>;
  return <span className="chip plain">Planned</span>;
}

export const STUDENT_STATUS: Record<string, string> = { booked: 'Booked', done: 'Had it', missed: 'Didn’t come', cancelled: 'Cancelled' };

export function Stars({ value }: { value: number }) {
  return (
    <span className="nowrap" aria-label={`${value} of 5`} title={`${value} of 5`}>
      {[1, 2, 3, 4, 5].map((i) => (
        <Star key={i} size={13} aria-hidden fill={i <= Math.round(value) ? 'currentColor' : 'none'} style={{ color: 'var(--warning)', verticalAlign: '-2px' }} />
      ))}
    </span>
  );
}

/** A week of hours to edit: a row a window. */
export function HoursEditor({ hours, saving, onSave, error }: { hours: SupportWindow[]; saving: boolean; onSave: (h: SupportWindow[]) => void; error?: React.ReactNode }) {
  const [rows, setRows] = useState<SupportWindow[]>(hours);
  const set = (i: number, w: Partial<SupportWindow>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...w } : r)));
  const changed = JSON.stringify(rows) !== JSON.stringify(hours);
  return (
    <div className="stack" style={{ gap: 10 }}>
      {rows.length === 0 && <p className="small muted">No hours yet: sessions are planned inside them, so add at least one window.</p>}
      {rows.map((r, i) => (
        <div key={i} className="toolbar" style={{ gap: 8 }}>
          <select className="select" value={r.weekday} aria-label="Day" onChange={(e) => set(i, { weekday: Number(e.target.value) })} style={{ minWidth: 140 }}>
            {DAYS.map((d, k) => (
              <option key={d} value={k + 1}>
                {d}
              </option>
            ))}
          </select>
          <input className="input" type="time" step={300} value={r.starts} aria-label="From" onChange={(e) => set(i, { starts: e.target.value })} style={{ width: 120 }} />
          <span className="small muted">to</span>
          <input className="input" type="time" step={300} value={r.ends} aria-label="To" onChange={(e) => set(i, { ends: e.target.value })} style={{ width: 120 }} />
          <button type="button" className="btn secondary small" onClick={() => setRows(rows.filter((_, j) => j !== i))}>
            Remove
          </button>
        </div>
      ))}
      <div className="toolbar">
        <button type="button" className="btn secondary small" disabled={rows.length >= 21} onClick={() => setRows([...rows, { weekday: rows.at(-1)?.weekday ?? 1, starts: '15:00', ends: '18:00' }])}>
          Add a window
        </button>
        <button type="button" className="btn small" disabled={!changed || saving} onClick={() => onSave(rows)}>
          {saving ? 'Saving…' : 'Save the hours'}
        </button>
      </div>
      {error}
    </div>
  );
}
