import { useSearchParams } from 'react-router';

import { readingHolliHop, type Place, type PlaceOptions, type SatPeriod, type SatResult, type SatStatus, type SatSubject } from '../api/hooks';
import { PlaceFilter, readPlace, writePlace } from '../components/PlaceFilter';
import { Loading } from '../components/ui';
import { msg, num, t } from '../i18n';
import { cap, isDate, mediumDate, monthYear, schoolToday } from '../lib/dates';

// Words and small pieces the SAT results' pages share (spec 37).

/** Loading; while HolliHop is still being read, why it takes a while. */
export function Waiting({ reason }: { reason: unknown }) {
  if (!readingHolliHop(reason)) return <Loading />;
  return <Loading label={t('Reading HolliHop’s students, groups and teachers. After the API restarts this takes a minute or two; the page fills in by itself.')} />;
}

// Marked with msg(): shown with t(SUBJECT[s]). R&W reads the same in every language.
export const SUBJECT: Record<SatSubject, string> = { math: msg('Math'), english: msg('Reading and Writing') };
export const SUBJECT_SHORT: Record<SatSubject, string> = { math: msg('Math'), english: 'R&W' };

export const STATUS: Record<SatStatus, { label: string; tone: string; help: string }> = {
  counted: { label: msg('Counted'), tone: 'success', help: msg('In the statistics, for the teachers it names.') },
  review: { label: msg('To check'), tone: 'warning', help: msg('Waiting for a person: the student, the teacher or the file is unsure.') },
  not_ours: { label: msg('Not ours'), tone: '', help: msg('Not counted: a person said the student isn’t ours.') },
  rejected: { label: msg('Set aside'), tone: 'danger', help: msg('Not counted: not College Board’s report, or edited.') },
};

export const STATUS_ORDER: SatStatus[] = ['review', 'counted', 'not_ours', 'rejected'];

export const MATCH: Record<SatResult['match'], string> = {
  matched: msg('Matched by name'),
  unclear: msg('More than one student fits'),
  later: msg('Joined after the test'),
  unknown: msg('No such student in HolliHop'),
  person: msg('Chosen by a person'),
  sender: msg('Credited from the sender’s results'),
  online: msg('Online: not in a HolliHop group before the test'),
};

export const VALIDITY: Record<SatResult['validity'], { label: string; tone: string }> = {
  original: { label: msg('College Board’s PDF'), tone: 'success' },
  resaved: { label: msg('Saved again'), tone: 'warning' },
  inconsistent: { label: msg('Figures don’t agree'), tone: 'danger' },
  picture: { label: msg('Picture'), tone: '' },
};

export function StatusChip({ status }: { status: SatStatus }) {
  const s = STATUS[status];
  return (
    <span className={`chip ${s.tone}`} title={t(s.help)}>
      {t(s.label)}
    </span>
  );
}

/** "October 2025": a sitting, as people name it, standing on its own (a cell, a heading). */
export const sittingName = (date: string) => cap(monthYear(date));

/** English only: the pages count with tn(). Kept for the school's pages until they do too. */
export const plural = (n: number, one: string, many = `${one}s`) => `${num(n)} ${n === 1 ? one : many}`;

/** An amount in so'm, a space every three digits: "10 000 000 so'm", "10 000 000 сум". */
export const som = (n: number) => `${Math.round(n).toString().replace(/\B(?=(\d{3})+(?!\d))/g, '\u00a0')}\u00a0${t('so’m')}`;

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
    { key: 'all', label: msg('All time'), from: '', to: '' },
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

/**
 * The period to end a sentence: "in 2025", "in 2026 so far", "between 1 Aug
 * 2025 and 31 Jan 2026", "since…", "before…"; null for all time, which each
 * sentence words itself ("No results yet").
 */
export function periodPhrase(p: SatPeriod): string | null {
  if (!p.from && !p.to) return null;
  const y = p.from.slice(0, 4);
  if (p.from === `${y}-01-01` && p.to === `${y}-12-31`) return t('in {year}', { year: y });
  if (p.from === thisYear().from && p.to === thisYear().to) return t('in {year} so far', { year: y });
  if (p.from && p.to) return t('between {from} and {to}', { from: mediumDate(p.from), to: mediumDate(p.to) });
  if (p.from) return t('since {from}', { from: mediumDate(p.from) });
  return t('before {to}', { to: mediumDate(p.to) });
}

/** The period as a heading: "2026", "All time", "1 Mar 2026 to 9 Dec 2026". */
export function periodTitle(p: SatPeriod): string {
  if (!p.from && !p.to) return t('All time');
  const y = p.from.slice(0, 4);
  if (p.from === `${y}-01-01` && (p.to === `${y}-12-31` || p.to === thisYear().to)) return y;
  if (p.from && p.to) return t('{from} to {to}', { from: mediumDate(p.from), to: mediumDate(p.to) });
  if (p.from) return t('Since {from}', { from: mediumDate(p.from) });
  return t('Before {to}', { to: mediumDate(p.to) });
}

type Comparison = { from: string; to: string };

/** A whole year, the same days of an earlier year (1 Jan to 9 Dec), or other dates. */
function compareKind(c: Comparison): 'year' | 'same' | 'dates' {
  const y = c.from.slice(0, 4);
  if (c.from === `${y}-01-01` && c.to === `${y}-12-31`) return 'year';
  if (c.from.slice(0, 4) === c.to.slice(0, 4)) return 'same';
  return 'dates';
}

/** What the comparison is, as a label: "2025", "Same days of 2025", "1 Jan 2025 to 9 Dec 2025". */
export function compareLabel(c: Comparison): string {
  const year = c.from.slice(0, 4);
  const kind = compareKind(c);
  if (kind === 'year') return year;
  if (kind === 'same') return t('Same days of {year}', { year });
  return t('{from} to {to}', { from: mediumDate(c.from), to: mediumDate(c.to) });
}

/** The comparison to end a phrase: "in 2025", "in the same days of 2025", "between 1 Jan 2025 and 9 Dec 2025". */
export function compareIn(c: Comparison): string {
  const year = c.from.slice(0, 4);
  const kind = compareKind(c);
  if (kind === 'year') return t('in {year}', { year });
  if (kind === 'same') return t('in the same days of {year}', { year });
  return t('between {from} and {to}', { from: mediumDate(c.from), to: mediumDate(c.to) });
}

/** "compared with 2025", "compared with the same days of 2025", "compared with 1 Jan 2025 to 9 Dec 2025". */
export function compareWith(c: Comparison): string {
  const year = c.from.slice(0, 4);
  const kind = compareKind(c);
  if (kind === 'year') return t('compared with {year}', { year });
  if (kind === 'same') return t('compared with the same days of {year}', { year });
  return t('compared with {from} to {to}', { from: mediumDate(c.from), to: mediumDate(c.to) });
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
      <div className="seg" role="group" aria-label={t('Period')}>
        {list.map((x) => (
          <button key={x.key} type="button" className={chosen === x.key ? 'on' : ''} aria-pressed={chosen === x.key} onClick={() => onChange({ from: x.from, to: x.to })}>
            {x.key === 'all' ? t(x.label) : x.label}
          </button>
        ))}
        <button
          type="button"
          className={chosen === 'custom' ? 'on' : ''}
          aria-pressed={chosen === 'custom'}
          onClick={() => chosen !== 'custom' && onChange({ from: period.from || thisYear().from, to: period.to || schoolToday() })}>
          {t('Choose days')}
        </button>
      </div>
      {chosen === 'custom' && (
        <span className="sat-days">
          <input className="input" type="date" aria-label={t('From|date')} value={period.from} max={period.to || undefined} onChange={(e) => onChange({ from: e.target.value })} />
          <span className="small">{t('to|between dates')}</span>
          <input className="input" type="date" aria-label={t('To|date')} value={period.to} min={period.from || undefined} onChange={(e) => onChange({ to: e.target.value })} />
        </span>
      )}
      {places && <PlaceFilter place={shown ?? period.place} options={places} onChange={(place) => onChange({ place })} />}
    </div>
  );
}
