import { useSearchParams } from 'react-router';

import { readingHolliHop, type SatPeriod, type SatResult, type SatStatus, type SatSubject } from '../api/hooks';
import { Loading } from '../components/ui';
import { isDate, schoolToday } from '../lib/dates';

// Words and small pieces the SAT results' pages share (spec 37).

/** Loading; while HolliHop is still being read, why it takes a while. */
export function Waiting({ reason }: { reason: unknown }) {
  if (!readingHolliHop(reason)) return <Loading />;
  return <Loading label="Reading HolliHop’s students, groups and teachers. After the API restarts this takes a minute or two; the page fills in by itself." />;
}

export const SUBJECT: Record<SatSubject, string> = { math: 'Math', english: 'Reading and Writing' };
export const SUBJECT_SHORT: Record<SatSubject, string> = { math: 'Math', english: 'R&W' };

export const STATUS: Record<SatStatus, { label: string; tone: string; help: string }> = {
  counted: { label: 'Counted', tone: 'success', help: 'In the statistics, for the teachers it names.' },
  review: { label: 'To check', tone: 'warning', help: 'Waiting for a person: the student, the teacher or the file is unsure.' },
  not_ours: { label: 'Not ours', tone: '', help: 'The student isn’t in HolliHop, or joined after the test.' },
  rejected: { label: 'Set aside', tone: 'danger', help: 'Not counted: not College Board’s report, or edited.' },
};

export const STATUS_ORDER: SatStatus[] = ['review', 'counted', 'not_ours', 'rejected'];

export const MATCH: Record<SatResult['match'], string> = {
  matched: 'Matched by name',
  unclear: 'More than one student fits',
  later: 'Joined after the test',
  unknown: 'No such student in HolliHop',
  person: 'Chosen by a person',
  sender: 'Credited from the sender’s results',
};

export const VALIDITY: Record<SatResult['validity'], { label: string; tone: string }> = {
  original: { label: 'College Board’s PDF', tone: 'success' },
  resaved: { label: 'Saved again', tone: 'warning' },
  inconsistent: { label: 'Figures don’t agree', tone: 'danger' },
  picture: { label: 'Picture', tone: '' },
};

export function StatusChip({ status }: { status: SatStatus }) {
  const s = STATUS[status];
  return (
    <span className={`chip ${s.tone}`} title={s.help}>
      {s.label}
    </span>
  );
}

const monthFmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', month: 'short' });
const monthYearFmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', month: 'long', year: 'numeric' });

/** "Oct" for a sitting's date. */
export const month = (date: string) => monthFmt.format(new Date(`${date}T00:00:00Z`));
/** "October 2025": a sitting, as people name it. */
export const sittingName = (date: string) => monthYearFmt.format(new Date(`${date}T00:00:00Z`));

export const plural = (n: number, one: string, many = `${one}s`) => `${n.toLocaleString('en-GB')} ${n === 1 ? one : many}`;

// ---- The period and the branch, kept in the address ----

/** A school year runs from August to July: the year it starts in. */
export function schoolYear(today = schoolToday()): number {
  const y = Number(today.slice(0, 4));
  return Number(today.slice(5, 7)) >= 8 ? y : y - 1;
}

export type Preset = { key: string; label: string; from: string; to: string };

export function presets(today = schoolToday()): Preset[] {
  const y = schoolYear(today);
  const years = [y, y - 1, y - 2].map((s) => ({ key: String(s), label: `${s}/${String((s + 1) % 100).padStart(2, '0')}`, from: `${s}-08-01`, to: `${s + 1}-07-31` }));
  return [{ key: 'all', label: 'All time', from: '', to: '' }, ...years];
}

/** The page's period and branch (?from=&to=&office=), and a way to change them. */
export function usePeriod(): [SatPeriod, (next: Partial<SatPeriod>) => void, string] {
  const [params, setParams] = useSearchParams();
  const from = params.get('from');
  const to = params.get('to');
  const office = params.get('office');
  const period: SatPeriod = {
    from: isDate(from) ? from : '',
    to: isDate(to) ? to : '',
    office: office && /^\d+$/.test(office) ? Number(office) : 0,
  };
  const set = (next: Partial<SatPeriod>) =>
    setParams(
      (p) => {
        const merged = { ...period, ...next };
        for (const k of ['from', 'to'] as const) {
          if (merged[k]) p.set(k, merged[k]);
          else p.delete(k);
        }
        if (merged.office > 0) p.set('office', String(merged.office));
        else p.delete('office');
        return p;
      },
      { replace: true },
    );
  return [period, set, params.toString()];
}

const dayFmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', day: 'numeric', month: 'short', year: 'numeric' });
const day = (d: string) => dayFmt.format(new Date(`${d}T00:00:00Z`));

/** The period to end a sentence: "yet", "in the school year 2025/26", "between 1 Aug 2025 and 31 Jan 2026". */
export function periodPhrase(p: SatPeriod): string {
  const preset = presets().find((x) => x.from === p.from && x.to === p.to);
  if (preset) return preset.key === 'all' ? 'yet' : `in the school year ${preset.label}`;
  if (p.from && p.to) return `between ${day(p.from)} and ${day(p.to)}`;
  if (p.from) return `since ${day(p.from)}`;
  return `before ${day(p.to)}`;
}

/** The filter row: a school year (or any days) and a branch. */
export function PeriodBar({ period, onChange, offices }: { period: SatPeriod; onChange: (next: Partial<SatPeriod>) => void; offices: { id: number; name: string }[] }) {
  const list = presets();
  const chosen = list.find((x) => x.from === period.from && x.to === period.to)?.key ?? 'custom';
  return (
    <div className="toolbar sat-filters">
      <div className="seg" role="group" aria-label="Period">
        {list.map((x) => (
          <button key={x.key} type="button" className={chosen === x.key ? 'on' : ''} aria-pressed={chosen === x.key} onClick={() => onChange({ from: x.from, to: x.to })}>
            {x.label}
          </button>
        ))}
        <button
          type="button"
          className={chosen === 'custom' ? 'on' : ''}
          aria-pressed={chosen === 'custom'}
          onClick={() => chosen !== 'custom' && onChange({ from: period.from || `${schoolYear()}-08-01`, to: schoolToday() })}>
          Choose days
        </button>
      </div>
      {chosen === 'custom' && (
        <>
          <input className="input" type="date" aria-label="From" value={period.from} max={period.to || undefined} onChange={(e) => onChange({ from: e.target.value })} />
          <span className="small muted">to</span>
          <input className="input" type="date" aria-label="To" value={period.to} min={period.from || undefined} onChange={(e) => onChange({ to: e.target.value })} />
        </>
      )}
      {offices.length > 1 && (
        <label>
          <span className="visually-hidden">Branch</span>
          <select className="select" value={period.office || ''} onChange={(e) => onChange({ office: e.target.value === '' ? 0 : Number(e.target.value) })}>
            <option value="">All branches</option>
            {offices.map((o) => (
              <option key={o.id} value={o.id}>
                {o.name}
              </option>
            ))}
          </select>
        </label>
      )}
    </div>
  );
}

/** A teacher's photo, or their initials until there is one. */
export function Avatar({ name, photo, size = 36 }: { name: string; photo: string | null; size?: number }) {
  const initials = name
    .split(/\s+/)
    .filter(Boolean)
    .map((w) => w[0])
    .join('')
    .slice(0, 2)
    .toUpperCase();
  return photo ? (
    <img className="sat-avatar" src={photo} alt="" width={size} height={size} style={{ width: size, height: size }} />
  ) : (
    <span className="sat-avatar" aria-hidden style={{ width: size, height: size, fontSize: Math.round(size * 0.36) }}>
      {initials}
    </span>
  );
}
