import { useSearchParams } from 'react-router';

import { readingHolliHop, type Place, type PlaceOptions, type SatPeriod, type SatResult, type SatStatus, type SatSubject } from '../api/hooks';
import { PlaceFilter, readPlace, writePlace } from '../components/PlaceFilter';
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
  not_ours: { label: 'Not ours', tone: '', help: 'Not counted: a person said the student isn’t ours.' },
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
  online: 'Online: not in a HolliHop group before the test',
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

/** An amount in so'm, a space every three digits: "10 000 000 so'm". */
export const som = (n: number) => `${Math.round(n).toString().replace(/\B(?=(\d{3})+(?!\d))/g, '\u00a0')}\u00a0so\u2019m`;

// ---- The period and the place, kept in the address ----

/** The calendar year of a date (school time). */
export const yearOf = (today = schoolToday()) => Number(today.slice(0, 4));

export type Preset = { key: string; label: string; from: string; to: string };

/**
 * The periods to choose: this year so far (the default), the years before
 * that have results (two at least), and all time.
 */
export function presets(years: number[] = [], today = schoolToday()): Preset[] {
  const y = yearOf(today);
  const list = [...new Set([y, y - 1, ...years])].filter((v) => v <= y).sort((a, b) => b - a);
  return [
    ...list.map((v) => ({ key: String(v), label: String(v), from: `${v}-01-01`, to: v === y ? today : `${v}-12-31` })),
    { key: 'all', label: 'All time', from: '', to: '' },
  ];
}

/** This year so far: the page's period when the address names none. */
export const thisYear = (today = schoolToday()) => ({ from: `${yearOf(today)}-01-01`, to: today });

/**
 * The page's period and place (?from=&to=, ?all for all time, none: this
 * year so far; ?dept=&region=&office=), and a way to change them.
 */
export function usePeriod(): [SatPeriod, (next: Partial<SatPeriod>) => void, string] {
  const [params, setParams] = useSearchParams();
  const from = params.get('from');
  const to = params.get('to');
  const named = isDate(from) || isDate(to);
  const period: SatPeriod = {
    ...(named ? { from: isDate(from) ? from : '', to: isDate(to) ? to : '' } : params.has('all') ? { from: '', to: '' } : thisYear()),
    place: readPlace(params),
  };
  const set = (next: Partial<SatPeriod>) =>
    setParams(
      (p) => {
        const merged = { ...period, ...next };
        const now = thisYear();
        const isDefault = merged.from === now.from && merged.to === now.to;
        for (const k of ['from', 'to'] as const) {
          if (merged[k] && !isDefault) p.set(k, merged[k]);
          else p.delete(k);
        }
        if (!merged.from && !merged.to) p.set('all', '');
        else p.delete('all');
        writePlace(p, merged.place);
        return p;
      },
      { replace: true },
    );
  return [period, set, params.toString()];
}

const dayFmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', day: 'numeric', month: 'short', year: 'numeric' });
const dayMonthFmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', day: 'numeric', month: 'long' });
export const day = (d: string) => dayFmt.format(new Date(`${d}T00:00:00Z`));
/** "9 December". */
export const dayMonth = (d: string) => dayMonthFmt.format(new Date(`${d}T00:00:00Z`));

/** The period to end a sentence: "yet", "in 2025", "in 2026 so far", "between 1 Aug 2025 and 31 Jan 2026". */
export function periodPhrase(p: SatPeriod): string {
  if (!p.from && !p.to) return 'yet';
  const y = p.from.slice(0, 4);
  if (p.from === `${y}-01-01` && p.to === `${y}-12-31`) return `in ${y}`;
  if (p.from === thisYear().from && p.to === thisYear().to) return `in ${y} so far`;
  if (p.from && p.to) return `between ${day(p.from)} and ${day(p.to)}`;
  if (p.from) return `since ${day(p.from)}`;
  return `before ${day(p.to)}`;
}

/** The period as a heading: "2026", "All time", "1 Mar 2026 to 9 Dec 2026". */
export function periodTitle(p: SatPeriod): string {
  if (!p.from && !p.to) return 'All time';
  const y = p.from.slice(0, 4);
  if (p.from === `${y}-01-01` && (p.to === `${y}-12-31` || p.to === thisYear().to)) return y;
  if (p.from && p.to) return `${day(p.from)} to ${day(p.to)}`;
  if (p.from) return `Since ${day(p.from)}`;
  return `Before ${day(p.to)}`;
}

/**
 * What the comparison is, to end a sentence: "the same days of 2025" (1 Jan
 * to 9 Dec), "2025" (a whole year), or the dates.
 */
export function comparePhrase(c: { from: string; to: string }): string {
  const y = c.from.slice(0, 4);
  if (c.from === `${y}-01-01` && c.to === `${y}-12-31`) return y;
  if (c.from.slice(0, 4) === c.to.slice(0, 4)) return `the same days of ${y}`;
  return `${day(c.from)} to ${day(c.to)}`;
}

/**
 * The filter row: a year (or any days) and, given `places`, the place.
 * `shown` is the place as the API read it. `dark`: on the page's dark header.
 */
export function PeriodBar({
  period,
  onChange,
  places,
  shown,
  years = [],
  dark = false,
}: {
  period: SatPeriod;
  onChange: (next: Partial<SatPeriod>) => void;
  places?: PlaceOptions;
  shown?: Place;
  years?: number[];
  dark?: boolean;
}) {
  const list = presets(years);
  const chosen = list.find((x) => x.from === period.from && x.to === period.to)?.key ?? 'custom';
  return (
    <div className={`toolbar sat-filters${dark ? ' on-dark' : ''}`}>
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
          onClick={() => chosen !== 'custom' && onChange({ from: period.from || thisYear().from, to: period.to || schoolToday() })}>
          Choose days
        </button>
      </div>
      {chosen === 'custom' && (
        <span className="sat-days">
          <input className="input" type="date" aria-label="From" value={period.from} max={period.to || undefined} onChange={(e) => onChange({ from: e.target.value })} />
          <span className="small">to</span>
          <input className="input" type="date" aria-label="To" value={period.to} min={period.from || undefined} onChange={(e) => onChange({ to: e.target.value })} />
        </span>
      )}
      {places && <PlaceFilter place={shown ?? period.place} options={places} onChange={(place) => onChange({ place })} />}
    </div>
  );
}
