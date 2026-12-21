import { ArrowDown, ArrowUp, Search } from 'lucide-react';
import { useMemo, useState, type ReactNode } from 'react';
import { useSearchParams } from 'react-router';

import { useSchoolStats, type Place, type SchoolBranch, type SchoolCount, type SchoolMonth, type SchoolPeriod, type SchoolStats, type SchoolTeacher } from '../api/hooks';
import { isEverywhere, PlaceFilter, placeName, readPlace, writePlace } from '../components/PlaceFilter';
import { ErrorNotice } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { cap, clock, longDate, monthName, monthShort, monthYear, shortDate } from '../lib/dates';
import { ChartCard, useTip } from '../results/charts';
import { Waiting } from '../results/common';
import { branch, properName } from '../lib/names';
import art from './art/school.webp';
import { Bar, ColumnChart, Heatmap, Legend, num, pct, quoted, weekday, type Cell, type Group, type Series } from './charts';

// The school's statistics (spec 38), for the CEO: everything HolliHop knows,
// counted. Today's figures first (who studies, who teaches, the hours), then
// the year so far against the same days of the year before, month by month,
// what became of the students who came, then the branches, the teachers,
// the courses, where new students come from and the week's timetable. The
// header is a dark band like the SAT statistics', its picture made for it
// with Higgsfield (the school lit at night); the rest are cards, every chart
// with its table. The place filter (spec 38.5) narrows every figure to a
// department, a region or a branch; offices left out count nowhere.

/** "Oct" for a month 1–12. */
const monShort = (m: number) => monthShort(`2000-${String(m).padStart(2, '0')}-01`);
/** "October" for a month 1–12, as it stands in a sentence ("октябрь"). */
const month = (m: number) => monthName(m - 1);
/** This month and the one before, 1–12. */
const thisMonth = (d: SchoolStats) => Number(d.today.slice(5, 7));
const lastMonth = (d: SchoolStats) => ((thisMonth(d) + 10) % 12) + 1;
const TEACHERS_SHOWN = 15;
/** The timetable's grid: lessons starting from 7:00 to 22:59. */
const DAY_FROM = 7;
const DAY_TO = 22;

/** Hours as shown: whole from 100 up. */
const hoursValue = (h: number) => (h >= 100 ? Math.round(h) : Math.round(h * 10) / 10);
const hours = (h: number) => num(hoursValue(h));
/** A figure to one decimal, as num() shows it: what a counted phrase agrees with. */
const r1 = (n: number) => Math.round(n * 10) / 10;

export function SchoolPage() {
  const [search, setSearch] = useSearchParams();
  const year = Number(search.get('year')) || 0;
  const place = readPlace(search);
  const q = useSchoolStats(year, place);
  const set = (next: { year?: number; place?: Place }) => {
    const s = new URLSearchParams(search);
    if (next.year !== undefined) {
      if (next.year) s.set('year', String(next.year));
      else s.delete('year');
    }
    if (next.place) writePlace(s, next.place);
    setSearch(s, { replace: true });
  };
  const d = q.data;
  return (
    <div className="stack sat-page sch-page">
      <Hero d={d} onChange={set} />
      {q.isPending ? (
        <Waiting reason={q.failureReason} />
      ) : q.isError ? (
        <ErrorNotice error={q.error} />
      ) : (
        <div className={`stack sch-body${q.isPlaceholderData ? ' sat-refetching' : ''}`}>
          <Today d={d!} />
          <YearSoFar d={d!} />
          <MonthByMonth d={d!} />
          <WhoStays d={d!} />
          {d!.place.office === 0 && d!.branches.length > 1 && <Branches d={d!} onPick={(id) => set({ place: { dept: '', region: 0, office: id } })} />}
          <Teachers d={d!} />
          <div className="sat-pair">
            <Counts title={t('Courses')} sub={t('Students in groups now, by course. A student in two courses counts in each.')} rows={d!.courses} name={course} />
            <Counts title={t('How they study')} sub={t('Students in groups now, by the kind of group.')} rows={d!.learning_types} name={learningType} />
          </div>
          <Sources d={d!} />
          <Timetable d={d!} />
          <HowCounted d={d!} />
        </div>
      )}
    </div>
  );
}

// ---- Words ----

/**
 * Whether the year shown is still going: then it is set against the same
 * days of the year before ("2026 so far"), else against the whole year.
 */
const soFar = (d: SchoolStats) => d.period.to === d.today;

/** "2026 so far" or "2025". */
function yearTitle(d: SchoolStats) {
  return soFar(d) ? t('{year} so far', { year: d.year }) : String(d.year);
}

/** "in the same days of 2025" or "in 2025": what the year is set against, as Change words it. */
function inBefore(d: SchoolStats) {
  return soFar(d) ? t('in the same days of {year}', { year: d.year - 1 }) : t('in {year}', { year: d.year - 1 });
}

/** Where students heard of SATMAKON: names stay as they are. */
const BRAND: Record<string, string> = {
  INSTA: 'Instagram',
  INSTAGRAM: 'Instagram',
  TELEGRAM: 'Telegram',
  FACEBOOK: 'Facebook',
  GOOGLE: 'Google',
  'YOU TUBE': 'YouTube',
  YOUTUBE: 'YouTube',
};

const SOURCE: Record<string, string> = {
  TARGET: msg('Targeted ads'),
  FRIEND: msg('A friend'),
  'CALL CENTER': msg('Call centre'),
  TEACHERS: msg('Teachers'),
  RESULT: msg('Results posts'),
};

function sourceName(s: { name: string; kind: string }) {
  if (s.kind === 'other') return t('Everything else');
  if (s.kind === 'none') return t('Not written down');
  const words = SOURCE[s.name];
  return words ? t(words) : (BRAND[s.name] ?? properName(s.name));
}

const TYPE: Record<string, string> = {
  GROUP: msg('Groups in a branch'),
  ONLINE: msg('Online groups'),
  'IV OFFLINE': msg('One to one, in a branch'),
  'IV ONLINE': msg('One to one, online'),
};

function learningType(name: string) {
  if (name === '') return t('Studying, in no group now');
  const words = TYPE[name.toUpperCase()];
  return words ? t(words) : properName(name);
}

// A course's name is HolliHop's, so it stays in English: only its capitals are tidied.
const WORD: Record<string, string> = { SAT: 'SAT', AP: 'AP', ENG: 'English', MATH: 'Math', IELTS: 'IELTS', '-': ',' };

/** "SAT Booster, Core" for HolliHop's "SAT BOOSTER - Core". */
function course(name: string) {
  if (name === '') return t('Studying, in no group now');
  return name
    .split(/\s+/)
    .map((w) => WORD[w.toUpperCase()] ?? (w === w.toUpperCase() ? w.charAt(0) + w.slice(1).toLowerCase() : w))
    .join(' ')
    .replace(/ ,/g, ',');
}

// ---- Change against the year before ----

/**
 * Up or down against the year before as an arrow and a percentage (the
 * difference when there was nothing to compare with). Green is better:
 * more students is, more leaving isn't (`good="down"`). `when` is the time
 * set against, as words that stand on their own: "a year ago", "in 2025".
 */
function Change({ now, before, good = 'up', when }: { now: number; before: number | null | undefined; good?: 'up' | 'down'; when: string }) {
  if (before === null || before === undefined) return null;
  const diff = now - before;
  if (diff === 0 || (before === 0 && now === 0)) {
    return (
      <span className="sat-change same" title={t('The same as {when}', { when })}>
        {t('= same')}
      </span>
    );
  }
  const better = diff > 0 === (good === 'up');
  const p = before > 0 ? Math.round((Math.abs(diff) / before) * 100) : null;
  const text = p !== null && p < 1000 ? `${p}%` : num(Math.abs(diff));
  const vars = { diff: num(Math.abs(diff)), pct: p ?? 0, before: num(before), when };
  const words =
    diff > 0
      ? p !== null
        ? t('up {diff} ({pct}%) from {before} {when}', vars)
        : t('up {diff} from {before} {when}', vars)
      : p !== null
        ? t('down {diff} ({pct}%) from {before} {when}', vars)
        : t('down {diff} from {before} {when}', vars);
  return (
    <span className={`sat-change ${better ? 'up' : 'down'}`} title={words}>
      <span aria-hidden>
        {diff > 0 ? '▲' : '▼'} {text}
      </span>
      <span className="visually-hidden">{words}</span>
    </span>
  );
}

// ---- The header ----

function Hero({ d, onChange }: { d: SchoolStats | undefined; onChange: (next: { year?: number; place?: Place }) => void }) {
  const where = d ? placeName(d.place, d.places) : '';
  const n = d?.now;
  const ago = t('a year ago');
  return (
    <section className="sat-hero sch-hero" style={{ backgroundImage: `url(${art})` }}>
      <div className="sat-hero-text">
        <p className="sat-eyebrow">{where ? `SATMAKON, ${where}` : t('SATMAKON, every branch')}</p>
        <h1>{t('The school today')}</h1>
        <p className="sat-hero-sub">
          {d
            ? t('{date}. From HolliHop, read at {time}.', { date: cap(longDate(d.today)), time: clock(d.as_of) })
            : t('Students, teachers and hours, as HolliHop has them.')}
        </p>
      </div>
      {d && (
        <div className="toolbar sat-filters on-dark">
          {d.years.length > 1 && (
            <div className="seg" role="group" aria-label={t('Year')}>
              {d.years.map((y) => (
                <button key={y} type="button" className={y === d.year ? 'on' : ''} aria-pressed={y === d.year} onClick={() => onChange({ year: y === d.years.at(-1) ? 0 : y })}>
                  {y}
                </button>
              ))}
            </div>
          )}
          <PlaceFilter place={d.place} options={d.places} onChange={(place) => onChange({ place })} />
        </div>
      )}
      {n && (
        <div className="sat-headline">
          <Figure value={num(n.studying)} label={tn(n.studying, 'student studying now', 'students studying now')}>
            <Change now={n.in_groups} before={n.year_ago.in_groups} when={ago} />
            <span>{t('{now} in groups, {then} a year ago', { now: num(n.in_groups), then: num(n.year_ago.in_groups) })}</span>
          </Figure>
          <Figure value={num(n.teachers)} label={tn(n.teachers, 'teacher teaching now', 'teachers teaching now')}>
            <Change now={n.teachers} before={n.year_ago.teachers} when={ago} />
            <span>{t('{then} a year ago', { then: num(n.year_ago.teachers) })}</span>
          </Figure>
          <Figure value={hours(n.week_hours)} label={tn(hoursValue(n.week_hours), 'academic hour a week', 'academic hours a week')}>
            <Change now={n.week_hours} before={n.year_ago.week_hours} when={ago} />
            <span>{t('{then} a year ago', { then: hours(n.year_ago.week_hours) })}</span>
          </Figure>
          <Figure value={hours(n.month_hours)} label={tn(hoursValue(n.month_hours), 'hour taught in {month} so far', 'hours taught in {month} so far', { month: month(thisMonth(d!)) })}>
            <Change now={n.month_hours} before={n.year_ago.month_hours} when={t('in the same days a year ago')} />
            <span>{t('of {n} planned', { n: hours(n.month_planned) })}</span>
          </Figure>
        </div>
      )}
    </section>
  );
}

function Figure({ value, label, children }: { value: string; label: string; children?: ReactNode }) {
  return (
    <div className="sat-figure">
      <b className="tabular">{value}</b>
      <span className="sat-figure-label">{label}</span>
      {children && <span className="sat-figure-then">{children}</span>}
    </div>
  );
}

// ---- Today, in more detail ----

function Today({ d }: { d: SchoolStats }) {
  const n = d.now;
  const facts: [string, string, string?][] = [
    [num(n.groups), tn(n.groups, 'group running', 'groups running'), t('{then} a year ago', { then: num(n.year_ago.groups) })],
    [num(n.group_size), tn(r1(n.group_size), 'student in a group, on average', 'students in a group, on average')],
    [num(n.per_teacher), tn(r1(n.per_teacher), 'student a teacher has, on average', 'students a teacher has, on average')],
    [num(n.not_in_group), tn(n.not_in_group, 'studying in no group', 'studying in no group'), t('online or one to one, outside HolliHop’s groups')],
    [num(n.paused), tn(n.paused, 'paused their studies', 'paused their studies')],
    [hours(n.last_month_hours), tn(hoursValue(n.last_month_hours), 'hour taught in {month}', 'hours taught in {month}', { month: month(lastMonth(d)) })],
  ];
  if (isEverywhere(d.place)) facts.splice(3, 0, [num(n.staff), tn(n.staff, 'teacher on the staff', 'teachers on the staff'), t('not dismissed in HolliHop')]);
  return (
    <section className="sch-facts" aria-label={t('Today in more detail')}>
      {facts.map(([v, l, s]) => (
        <div key={l} className="sch-fact">
          <b className="tabular">{v}</b>
          <span>{l}</span>
          {s && <small>{s}</small>}
        </div>
      ))}
    </section>
  );
}

// ---- The year so far ----

type Trials = NonNullable<SchoolPeriod['trials']>;

/** The trial lessons that came due: the lead came, or didn't. */
const due = (x: Trials) => x.came + x.no_show;

function YearSoFar({ d }: { d: SchoolStats }) {
  const p = d.period;
  const b = d.before;
  const tr = p.trials;
  const bt = b.trials;
  const year = d.year - 1;
  // Of those who came to the trial lesson, how many stayed.
  const tried = (x: SchoolPeriod) => x.stayed + x.trial_left;
  return (
    <section className="stack sch-section">
      <div className="sch-section-head">
        <h2>{yearTitle(d)}</h2>
        <p className="muted">{soFar(d) ? t('Against the same days of {year}.', { year }) : t('Against {year}.', { year })}</p>
      </div>
      <div className="sch-kpis">
        <Kpi d={d} label={t('Came to SATMAKON')} value={p.new} before={b.new} note={t('Students whose HolliHop card was made')} />
        <Kpi
          d={d}
          label={t('Stayed after the trial')}
          value={p.stayed}
          before={b.stayed}
          note={t('{pct}% of those who came to it, {before}% in {year}', { pct: pct(p.stayed, tried(p)), before: pct(b.stayed, tried(b)), year })}
        />
        <Kpi d={d} label={t('Left after the trial')} value={p.trial_left} before={b.trial_left} good="down" note={t('Came to the trial lesson, didn’t stay')} />
        <Kpi
          d={d}
          label={t('Didn’t come to the trial')}
          value={tr ? tr.no_show : null}
          before={bt ? bt.no_show : null}
          good="down"
          note={
            tr
              ? bt && due(bt) > 0
                ? t('{pct}% of the trials booked, {before}% in {year}', { pct: pct(tr.no_show, due(tr)), before: pct(bt.no_show, due(bt)), year })
                : t('{pct}% of the trials booked', { pct: pct(tr.no_show, due(tr)) })
              : t('Not known: HolliHop’s leads couldn’t be read')
          }
        />
        <Kpi
          d={d}
          label={t('Left before finishing')}
          value={p.left}
          before={b.left}
          good="down"
          note={p.left_months > 0 ? tn(r1(p.left_months), 'After {n} month of study, half of them', 'After {n} months of study, half of them', { n: num(p.left_months) }) : undefined}
        />
        <Kpi
          d={d}
          label={t('Finished their course')}
          value={p.finished}
          before={b.finished}
          note={p.finished_months > 0 ? tn(r1(p.finished_months), 'After {n} month, half of them', 'After {n} months, half of them', { n: num(p.finished_months) }) : undefined}
        />
        <Kpi d={d} label={t('Paused their studies')} value={p.paused} before={b.paused} good="down" />
        <Kpi d={d} label={t('Academic hours taught')} value={p.hours} before={b.hours} note={tn(p.lessons, '{n} lesson of {minutes} minutes', '{n} lessons of {minutes} minutes', { minutes: d.hour_minutes })} />
      </div>
      <div className="sat-pair">
        <Funnel d={d} />
        <Leaving d={d} />
      </div>
      <TrialLessons d={d} />
    </section>
  );
}

function Kpi({ d, label, value, before, note, good = 'up' }: { d: SchoolStats; label: string; value: number | null; before: number | null; note?: string; good?: 'up' | 'down' }) {
  const year = d.year - 1;
  return (
    <div className="sch-kpi">
      <span className="sch-kpi-label">{label}</span>
      <b className="tabular">{value === null ? '?' : hours(value)}</b>
      <span className="sch-kpi-then">
        {value !== null && <Change now={value} before={before} when={inBefore(d)} good={good} />}
        {before !== null && (
          <span>
            {soFar(d) ? t('{value} in the same days of {year}', { value: hours(before), year }) : t('{value} in {year}', { value: hours(before), year })}
          </span>
        )}
      </span>
      {note && <small className="faint">{note}</small>}
    </div>
  );
}

type Step = { label: string; value: number };

/**
 * From the first call to those still studying, this year and the one before:
 * the leads, those who came to the trial lesson, then the students' cards.
 * Without leads, from the students who came.
 */
function Funnel({ d }: { d: SchoolStats }) {
  const leads = (d.period.trials?.leads ?? 0) > 0;
  const steps = (x: SchoolPeriod, withLeads: boolean): Step[] => [
    ...(withLeads && x.trials
      ? [
          { label: t('Got in touch'), value: x.trials.leads },
          { label: t('Came to the trial lesson'), value: x.trials.came },
        ]
      : [{ label: t('Came to SATMAKON'), value: x.new }]),
    { label: t('Stayed to study'), value: x.stayed },
    { label: t('Still studying today'), value: x.still_studying },
  ];
  const now = steps(d.period, leads);
  // The year before has shares of its own only when it starts from the same step.
  const same = !leads || (d.before.trials?.leads ?? 0) > 0;
  const then = steps(d.before, leads && same);
  const top = Math.max(1, now[0]!.value);
  const first = then[0]!.value;
  const rows = now.map((s) => ({ ...s, before: then.find((x) => x.label === s.label)?.value ?? null }));
  const share = (p: number) => (leads ? t('{pct}% of those who got in touch', { pct: p }) : t('{pct}% of those who came', { pct: p }));
  const y = { year: d.year, before: d.year - 1 };
  return (
    <ChartCard
      title={leads ? t('From first call to student') : t('From trial to student')}
      sub={
        leads
          ? soFar(d)
            ? t('The leads made in {year} so far, then the students who came in it, by what they are now. {before} beside them.', y)
            : t('The leads made in {year}, then the students who came in it, by what they are now. {before} beside them.', y)
          : soFar(d)
            ? t('The students who came in {year} so far, by what they are now. {before} beside them.', y)
            : t('The students who came in {year}, by what they are now. {before} beside them.', y)
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Step')}</th>
              <th>{d.year}</th>
              <th>{t('Share')}</th>
              <th>{d.year - 1}</th>
              <th>{t('Share')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.label}>
                <td>{r.label}</td>
                <td className="tabular">{num(r.value)}</td>
                <td className="tabular">{pct(r.value, now[0]!.value)}%</td>
                <td className="tabular">{r.before === null ? '' : num(r.before)}</td>
                <td className="tabular">{r.before === null || !same ? '' : `${pct(r.before, first)}%`}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <ol className="sch-funnel">
        {rows.map((r, i) => (
          <li key={r.label}>
            <div className="sch-funnel-bar" style={{ width: `${Math.min(Math.max((r.value / top) * 100, 2), 100)}%`, opacity: 1 - i * 0.12 }}>
              <b className="tabular">{num(r.value)}</b>
            </div>
            <div className="sch-funnel-text">
              <span>{r.label}</span>
              <span className="sch-funnel-then tabular">
                {i > 0 && <b>{share(pct(r.value, now[0]!.value))}</b>}
                {r.before !== null && (
                  <span className="faint">
                    {d.year - 1}: {num(r.before)}
                    {i > 0 && same && ` (${pct(r.before, first)}%)`}
                  </span>
                )}
              </span>
            </div>
          </li>
        ))}
      </ol>
    </ChartCard>
  );
}

/** Where a lead stands, from came to didn't, in the order the bar draws them. */
const TRIAL_PARTS = [
  { key: 'came', label: msg('Came to the trial'), color: 'var(--sch-studying)' },
  { key: 'waiting', label: msg('Booked, or still being called'), color: 'var(--sch-finished)' },
  { key: 'postponed', label: msg('Put it off'), color: 'var(--sch-paused)' },
  { key: 'no_show', label: msg('Didn’t come'), color: 'var(--sch-left)' },
] as const;

/** The CRM's kinds of status in words. */
const LEAD_KIND: Record<string, string> = {
  successful: msg('Came to the trial'),
  unsuccessful: msg('Didn’t come'),
  pending: msg('Put it off'),
  regular: msg('Booked, or still being called'),
};

/** How the period's trial lessons went, by the leads' status now, against the year before. */
function TrialLessons({ d }: { d: SchoolStats }) {
  const tip = useTip();
  const tr = d.period.trials;
  const bt = d.before.trials;
  if (!tr || tr.leads === 0) return null;
  const years = [{ year: d.year, x: tr }, ...(bt && bt.leads > 0 ? [{ year: d.year - 1, x: bt }] : [])];
  const leadCount = (n: number) => tn(n, '{n} lead', '{n} leads');
  const y = { year: d.year, before: d.year - 1 };
  return (
    <ChartCard
      title={t('Trial lessons')}
      sub={
        soFar(d)
          ? t('The leads made in {year} so far, by where they stand in HolliHop’s CRM now, against the same days of {before}.', y)
          : t('The leads made in {year}, by where they stand in HolliHop’s CRM now, against {before}.', y)
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Status in HolliHop')}</th>
              <th>{t('Means')}</th>
              <th>{d.year}</th>
              <th>{d.year - 1}</th>
            </tr>
          </thead>
          <tbody>
            {d.lead_statuses.map((s) => (
              <tr key={s.name}>
                <td>{s.name}</td>
                <td>{LEAD_KIND[s.kind] ? t(LEAD_KIND[s.kind]!) : t('No longer in the CRM’s list')}</td>
                <td className="tabular">{num(s.leads)}</td>
                <td className="tabular">{num(s.before)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="sat-chart sch-split-rows" onMouseLeave={tip.hide}>
        {years.map(({ year, x }) => (
          <div key={year} className="sch-split-row">
            <span className="sch-split-year">
              <b>{year}</b>
              <small className="faint tabular">{leadCount(x.leads)}</small>
            </span>
            <span className="sch-split" role="img" aria-label={`${year}: ${TRIAL_PARTS.map((p) => `${t(p.label)} ${num(x[p.key])}`).join(', ')}`}>
              {TRIAL_PARTS.filter((p) => x[p.key] > 0).map((p) => (
                <span
                  key={p.key}
                  style={{ flexGrow: x[p.key], background: p.color }}
                  onMouseMove={(e) =>
                    tip.at(e.currentTarget, e.clientX, e.clientY, `${year}, ${leadCount(x.leads)}`, [
                      { key: p.key, value: num(x[p.key]), label: `${t(p.label)}, ${pct(x[p.key], x.leads)}%`, color: p.color },
                    ])
                  }
                />
              ))}
            </span>
          </div>
        ))}
        {tip.view}
      </div>
      <div className="sch-split-key">
        {TRIAL_PARTS.map((p) => (
          <div key={p.key} className="sch-split-item">
            <i style={{ background: p.color }} aria-hidden />
            <span>{t(p.label)}</span>
            <b className="tabular">{num(tr[p.key])}</b>
            <span className="tabular faint">
              {pct(tr[p.key], tr.leads)}%{bt && bt.leads > 0 && `, ${d.year - 1}: ${num(bt[p.key])} (${pct(bt[p.key], bt.leads)}%)`}
            </span>
          </div>
        ))}
      </div>
    </ChartCard>
  );
}

/** Who stopped this year: before finishing, after it, a pause; and after the trial. */
function Leaving({ d }: { d: SchoolStats }) {
  const p = d.period;
  const b = d.before;
  const rows = [
    { label: t('Left before finishing'), now: p.left, then: b.left, color: 'var(--sch-left)', good: 'down' },
    { label: t('Finished their course'), now: p.finished, then: b.finished, color: 'var(--sch-finished)', good: 'up' },
    { label: t('Paused their studies'), now: p.paused, then: b.paused, color: 'var(--sch-paused)', good: 'down' },
    { label: t('Left after the trial'), now: p.trial_left, then: b.trial_left, color: 'var(--sch-trial)', good: 'down' },
  ] as const;
  const max = Math.max(1, ...rows.flatMap((r) => [r.now, r.then]));
  const y = { year: d.year, before: d.year - 1 };
  return (
    <ChartCard
      title={t('Who stopped')}
      sub={
        soFar(d)
          ? t('In {year} so far, by HolliHop’s dates. The lighter bar is the same days of {before}.', y)
          : t('In {year}, by HolliHop’s dates. The lighter bar is {before}.', y)
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Who')}</th>
              <th>{d.year}</th>
              <th>{d.year - 1}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.label}>
                <td>{r.label}</td>
                <td className="tabular">{num(r.now)}</td>
                <td className="tabular">{num(r.then)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="sat-rows">
        {rows.map((r) => (
          <div key={r.label} className="sch-pair-row">
            <span className="sat-row-name">{r.label}</span>
            <div className="sch-pair-bars">
              <Bar
                value={r.now}
                max={max}
                color={r.color}
                label={`${r.label}, ${d.year}`}
                after={<Change now={r.now} before={r.then} when={inBefore(d)} good={r.good} />}
              />
              <Bar value={r.then} max={max} color={`color-mix(in srgb, ${r.color} 38%, var(--surface))`} label={`${r.label}, ${d.year - 1}`} />
            </div>
          </div>
        ))}
      </div>
    </ChartCard>
  );
}

// ---- Month by month ----

const METRICS = [
  { key: 'new', label: msg('Came'), sub: msg('Students who came each month'), good: 'up' },
  { key: 'stayed', label: msg('Stayed'), sub: msg('Of those who came each month, how many stayed after the trial'), good: 'up' },
  { key: 'trial_left', label: msg('Left after the trial'), sub: msg('Of those who came each month, how many left after the trial lesson'), good: 'down' },
  { key: 'no_show', label: msg('Didn’t come'), sub: msg('Leads made each month who didn’t come to the trial lesson'), good: 'down' },
  { key: 'left', label: msg('Left'), sub: msg('Students who left before finishing, by HolliHop’s dates'), good: 'down' },
  { key: 'hours', label: msg('Hours'), sub: msg('Academic hours taught'), good: 'up' },
  { key: 'in_groups', label: msg('In groups'), sub: msg('Students in groups on the month’s last day (today, this month)'), good: 'up' },
] as const;

function MonthByMonth({ d }: { d: SchoolStats }) {
  const [metric, setMetric] = useState<(typeof METRICS)[number]['key']>('new');
  // Without the leads, nobody is known to have missed a trial.
  const metrics = METRICS.filter((x) => x.key !== 'no_show' || d.period.trials !== null);
  const m = metrics.find((x) => x.key === metric) ?? metrics[0]!;
  const series: Series[] = [
    { key: 'this', label: String(d.year), color: 'var(--sch-this)' },
    { key: 'last', label: String(d.year - 1), color: 'var(--sch-last)' },
  ];
  const val = (x: SchoolMonth | null) => (x ? x[m.key] : null);
  const groups: Group[] = d.months.map((x) => ({ key: String(x.month), tick: [monShort(x.month)], title: cap(month(x.month)), values: { this: val(x.this), last: val(x.last) } }));
  const y = { what: t(m.sub), year: d.year, before: d.year - 1 };
  return (
    <ChartCard
      title={t('Month by month')}
      sub={t('{what}, {year} beside {before}.', y)}
      legend={
        <div className="sch-chart-tools">
          <div className="seg sch-metrics" role="group" aria-label={t('What to show')}>
            {metrics.map((x) => (
              <button key={x.key} type="button" className={m.key === x.key ? 'on' : ''} aria-pressed={m.key === x.key} onClick={() => setMetric(x.key)}>
                {t(x.label)}
              </button>
            ))}
          </div>
          <Legend series={series} />
        </div>
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Month')}</th>
              {metrics.map((x) => (
                <th key={x.key} colSpan={2}>
                  {t(x.label)}
                </th>
              ))}
            </tr>
            <tr>
              <th />
              {metrics.map((x) => [<th key={`${x.key}-a`}>{d.year}</th>, <th key={`${x.key}-b`}>{d.year - 1}</th>])}
            </tr>
          </thead>
          <tbody>
            {d.months.map((x) => (
              <tr key={x.month}>
                <td>{cap(month(x.month))}</td>
                {metrics.map((k) => [
                  <td key={`${k.key}-a`} className="tabular">
                    {x.this ? hours(x.this[k.key]) : ''}
                  </td>,
                  <td key={`${k.key}-b`} className="tabular faint">
                    {x.last ? hours(x.last[k.key]) : ''}
                  </td>,
                ])}
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <ColumnChart
        groups={groups}
        series={series}
        label={t('{what}, {year} and {before}, by month', y)}
        format={m.key === 'hours' ? (v) => tn(r1(v), '{n} hour', '{n} hours', { n: num(v) }) : undefined}
      />
    </ChartCard>
  );
}

// ---- What became of those who came ----

const OUTCOMES: Series[] = [
  { key: 'studying', label: msg('Studying'), color: 'var(--sch-studying)' },
  { key: 'finished', label: msg('Finished'), color: 'var(--sch-finished)' },
  { key: 'paused', label: msg('Paused'), color: 'var(--sch-paused)' },
  { key: 'left', label: msg('Left before finishing'), color: 'var(--sch-left)' },
  { key: 'trial_left', label: msg('Left after the trial'), color: 'var(--sch-trial)' },
];

function WhoStays({ d }: { d: SchoolStats }) {
  const [share, setShare] = useState(false);
  const outcomes = OUTCOMES.map((o) => ({ ...o, label: t(o.label) }));
  const rows = d.cohorts;
  const groups: Group[] = rows.map((c) => {
    const [y, m] = c.month.split('-').map(Number) as [number, number];
    return {
      key: c.month,
      tick: [monShort(m).slice(0, 1).toUpperCase(), m === 1 || c === rows[0] ? String(y) : undefined],
      title: t('Came in {month} {year}', { month: month(m), year: y }),
      values: { studying: c.studying, finished: c.finished, paused: c.paused, left: c.left, trial_left: c.trial_left },
    };
  });
  const year = rows.filter((c) => c.month.startsWith(String(d.year)));
  const came = year.reduce((n, c) => n + c.new, 0);
  const still = year.reduce((n, c) => n + c.studying + c.finished, 0);
  return (
    <ChartCard
      title={t('What became of them')}
      sub={
        came > 0
          ? t('By the month they came, what they are now. Of the {came} who came in {year}, {pct}% are studying or have finished.', { came: num(came), year: d.year, pct: pct(still, came) })
          : t('By the month they came, what they are now.')
      }
      legend={
        <div className="sch-chart-tools">
          <div className="seg" role="group" aria-label={t('Show as')}>
            <button type="button" className={share ? '' : 'on'} aria-pressed={!share} onClick={() => setShare(false)}>
              {t('Students')}
            </button>
            <button type="button" className={share ? 'on' : ''} aria-pressed={share} onClick={() => setShare(true)}>
              {t('Share')}
            </button>
          </div>
          <Legend series={outcomes} />
        </div>
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Came in')}</th>
              <th>{t('Came')}</th>
              {outcomes.map((o) => (
                <th key={o.key}>{o.label}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((c) => (
              <tr key={c.month}>
                <td>{cap(monthYear(c.month))}</td>
                <td className="tabular">{num(c.new)}</td>
                {outcomes.map((o) => (
                  <td key={o.key} className="tabular">
                    {num(c[o.key as keyof typeof c] as number)}
                  </td>
                ))}
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <ColumnChart groups={groups} series={outcomes} stacked share={share} height={240} label={t('Students by the month they came and what they are now')} total={t('came')} />
    </ChartCard>
  );
}

// ---- Branches ----

function Branches({ d, onPick }: { d: SchoolStats; onPick: (id: number) => void }) {
  const rows = d.branches;
  const max = Math.max(1, ...rows.map((r) => Math.max(r.studying, r.in_groups_year_ago)));
  const name = (r: SchoolBranch) => (r.id === 0 ? t('No branch in HolliHop') : r.department === 'online' ? t('Online') : branch(r.name));
  const where = (r: SchoolBranch) => (r.department === 'offline' ? r.region || t('No region yet') : '');
  const leads = d.period.trials !== null;
  const year = { year: d.year };
  return (
    <ChartCard
      title={t('Branches')}
      sub={t('Students studying now in each, against those in its groups a year ago. Choose one to see the whole page for it.')}
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Branch')}</th>
              <th>{t('Region')}</th>
              <th>{t('Studying')}</th>
              <th>{t('In groups')}</th>
              <th>{t('A year ago')}</th>
              <th>{t('Groups')}</th>
              <th>{t('Teachers')}</th>
              <th>{t('Hours a week')}</th>
              <th>{t('Hours this month')}</th>
              <th>{t('Came in {year}', year)}</th>
              <th>{d.year - 1}</th>
              <th>{t('Stayed after the trial')}</th>
              {leads && <th>{t('Didn’t come to the trial')}</th>}
              <th>{t('Left in {year}', year)}</th>
              <th>{d.year - 1}</th>
              <th>{t('Hours in {year}', year)}</th>
              <th>{d.year - 1}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.id}>
                <td>{name(r)}</td>
                <td>{where(r)}</td>
                <td className="tabular">{num(r.studying)}</td>
                <td className="tabular">{num(r.in_groups)}</td>
                <td className="tabular">{num(r.in_groups_year_ago)}</td>
                <td className="tabular">{num(r.groups)}</td>
                <td className="tabular">{num(r.teachers)}</td>
                <td className="tabular">{hours(r.week_hours)}</td>
                <td className="tabular">{hours(r.month_hours)}</td>
                <td className="tabular">{num(r.new)}</td>
                <td className="tabular">{num(r.new_before)}</td>
                <td className="tabular">{pct(r.stayed, r.stayed + r.trial_left)}%</td>
                {leads && (
                  <td className="tabular">
                    {num(r.no_show)} ({pct(r.no_show, r.came + r.no_show)}%)
                  </td>
                )}
                <td className="tabular">{num(r.left)}</td>
                <td className="tabular">{num(r.left_before)}</td>
                <td className="tabular">{hours(r.hours)}</td>
                <td className="tabular">{hours(r.hours_before)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="sch-branches">
        {rows.map((r) => (
          <button key={r.id} type="button" className="sch-branch" disabled={r.id === 0} onClick={() => onPick(r.id)} aria-label={t('{branch}: show the page for this branch', { branch: name(r) })}>
            <span className="sch-branch-name">
              {name(r)}
              {where(r) && <small className="sat-row-where">{where(r)}</small>}
            </span>
            <span className="sch-branch-bar">
              <Bar
                value={r.studying}
                max={max}
                label={t('{branch}, studying now', { branch: name(r) })}
                after={<Change now={r.in_groups} before={r.in_groups_year_ago} when={t('in its groups a year ago')} />}
              />
            </span>
            <span className="sch-branch-facts faint">
              <span>{tn(r.groups, '{n} group', '{n} groups')}</span>
              <span>{tn(r.teachers, '{n} teacher', '{n} teachers')}</span>
              <span>{tn(hoursValue(r.week_hours), '{n} hour a week', '{n} hours a week', { n: hours(r.week_hours) })}</span>
              <span>
                {soFar(d)
                  ? t('{now} came in {year}, {then} in the same days of {before}', { now: num(r.new), then: num(r.new_before), year: d.year, before: d.year - 1 })
                  : t('{now} came in {year}, {then} in {before}', { now: num(r.new), then: num(r.new_before), year: d.year, before: d.year - 1 })}
              </span>
              <span>{t('{pct}% stayed after the trial', { pct: pct(r.stayed, r.stayed + r.trial_left) })}</span>
              {leads && r.came + r.no_show > 0 && <span>{t('{pct}% didn’t come to the trial', { pct: pct(r.no_show, r.came + r.no_show) })}</span>}
              <span>{t('{now} left, {then} in {year}', { now: num(r.left), then: num(r.left_before), year: d.year - 1 })}</span>
            </span>
          </button>
        ))}
      </div>
    </ChartCard>
  );
}

// ---- Teachers ----

type SortKey = 'name' | 'groups' | 'students' | 'week_hours' | 'month_hours' | 'last_month_hours' | 'hours' | 'hours_before';

function Teachers({ d }: { d: SchoolStats }) {
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: 'students', desc: true });
  const [all, setAll] = useState(false);
  const [find, setFind] = useState('');
  const working = d.teachers.filter((x) => x.working).length;
  const now = month(thisMonth(d));
  const last = month(lastMonth(d));
  const rows = useMemo(() => {
    const f = find.trim().toLowerCase();
    const list = d.teachers.filter((x) => !f || x.name.toLowerCase().includes(f));
    const dir = sort.desc ? -1 : 1;
    return [...list].sort((a, b) => (sort.key === 'name' ? dir * a.name.localeCompare(b.name) : dir * ((a[sort.key] as number) - (b[sort.key] as number)) || a.name.localeCompare(b.name)));
  }, [d.teachers, sort, find]);
  const shown = all || find ? rows : rows.slice(0, TEACHERS_SHOWN);
  const maxStudents = Math.max(1, ...d.teachers.map((x) => x.students));
  const maxWeek = Math.max(1, ...d.teachers.map((x) => x.week_hours));
  // "12 teaching now, 30 on the staff, 3 joined in 2026": the facts that apply.
  const facts = [
    tn(working, '{n} teaching now', '{n} teaching now'),
    isEverywhere(d.place) && tn(d.now.staff, '{n} on the staff', '{n} on the staff'),
    isEverywhere(d.place) && d.period.new_teachers > 0 && tn(d.period.new_teachers, '{n} joined in {year}', '{n} joined in {year}', { year: d.year }),
  ].filter(Boolean);
  const y = { year: d.year, before: d.year - 1 };
  const head = (key: SortKey, label: string, title?: string) => (
    <th aria-sort={sort.key === key ? (sort.desc ? 'descending' : 'ascending') : 'none'}>
      <button type="button" className="sch-sort" title={title} onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : key !== 'name' }))}>
        {label}
        {sort.key === key && (sort.desc ? <ArrowDown size={13} aria-hidden /> : <ArrowUp size={13} aria-hidden />)}
      </button>
    </th>
  );
  return (
    <section className="card sat-card">
      <div className="sat-card-head">
        <div>
          <h2>{t('Teachers')}</h2>
          <p className="small muted">
            {facts.join(', ')}. {t('Students in their groups now, the timetable’s hours a week, and the hours they taught.')}
          </p>
        </div>
        <label className="sch-find">
          <Search size={15} aria-hidden />
          <span className="visually-hidden">{t('Find a teacher')}</span>
          <input className="input" type="search" placeholder={t('Find a teacher')} value={find} onChange={(e) => setFind(e.target.value)} />
        </label>
      </div>
      <div className="sch-table">
        <table>
          <thead>
            <tr>
              {head('name', t('Teacher'))}
              {head('groups', t('Groups'))}
              {head('students', t('Students'))}
              {head('week_hours', t('Hours a week'), t('On the timetable now'))}
              {head('month_hours', cap(now), t('Taught in {month} so far', { month: now }))}
              {head('last_month_hours', cap(last))}
              {head('hours', String(d.year), soFar(d) ? t('Taught in {year} so far', y) : t('Taught in {year}', y))}
              {head('hours_before', String(d.year - 1), soFar(d) ? t('Taught in the same days of {year}', { year: d.year - 1 }) : t('Taught in {year}', { year: d.year - 1 }))}
            </tr>
          </thead>
          <tbody>
            {shown.map((x) => (
              <TeacherRow key={x.id} teacher={x} maxStudents={maxStudents} maxWeek={maxWeek} when={inBefore(d)} />
            ))}
            {shown.length === 0 && (
              <tr>
                <td colSpan={8} className="muted">
                  {t('No teacher by that name.')}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      {!find && rows.length > TEACHERS_SHOWN && (
        <button type="button" className="btn secondary small sat-more" onClick={() => setAll((a) => !a)}>
          {all ? t('Show fewer') : t('Show all {count}', { count: num(rows.length) })}
        </button>
      )}
    </section>
  );
}

function TeacherRow({ teacher: x, maxStudents, maxWeek, when }: { teacher: SchoolTeacher; maxStudents: number; maxWeek: number; when: string }) {
  const branches = x.branches.map(branch).join(', ');
  const state = x.fired
    ? branches
      ? t('{branches}, left the school', { branches })
      : t('Left the school')
    : !x.working
      ? branches
        ? t('{branches}, no groups now', { branches })
        : t('No groups now')
      : branches;
  return (
    <tr className={x.working ? '' : 'sch-idle'}>
      <td>
        <div className="sch-teacher">
          <b>{properName(x.name) || t('Teacher {id}', { id: x.id })}</b>
          <span className="small faint">{state}</span>
        </div>
      </td>
      <td className="tabular">{x.groups || ''}</td>
      <td className="sch-bar-cell">{x.students > 0 && <Bar value={x.students} max={maxStudents} label={t('Students')} />}</td>
      <td className="sch-bar-cell">{x.week_hours > 0 && <Bar value={x.week_hours} max={maxWeek} color="var(--sch-last)" label={t('Hours a week')} />}</td>
      <td className="tabular">{x.month_hours ? hours(x.month_hours) : ''}</td>
      <td className="tabular">{x.last_month_hours ? hours(x.last_month_hours) : ''}</td>
      <td className="tabular">
        <span className="sch-year-cell">
          {hours(x.hours)}
          {x.hours_before > 0 && <Change now={x.hours} before={x.hours_before} when={when} />}
        </span>
      </td>
      <td className="tabular faint">{x.hours_before ? hours(x.hours_before) : ''}</td>
    </tr>
  );
}

// ---- Courses and kinds of group ----

function Counts({ title, sub, rows, name }: { title: string; sub: string; rows: SchoolCount[]; name: (n: string) => string }) {
  const max = Math.max(1, ...rows.map((r) => r.students));
  return (
    <ChartCard
      title={title}
      sub={sub}
      table={
        <table>
          <thead>
            <tr>
              <th>{title}</th>
              <th>{t('Students')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.name}>
                <td>{name(r.name)}</td>
                <td className="tabular">{num(r.students)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="sat-rows">
        {rows.map((r) => (
          <div key={r.name} className="sat-row">
            <span className={`sat-row-name${r.name === '' ? ' faint' : ''}`}>{name(r.name)}</span>
            <Bar value={r.students} max={max} color={r.name === '' ? 'var(--line-strong)' : 'var(--sch-this)'} label={name(r.name)} />
          </div>
        ))}
      </div>
    </ChartCard>
  );
}

// ---- Where new students come from ----

function Sources({ d }: { d: SchoolStats }) {
  const rows = d.sources;
  const max = Math.max(1, ...rows.map((r) => r.new));
  const when = inBefore(d);
  return (
    <ChartCard
      title={t('Where new students come from')}
      sub={
        soFar(d)
          ? t('How the students who came in {year} so far heard of SATMAKON, as written on their HolliHop card, and how many stayed after the trial.', { year: d.year })
          : t('How the students who came in {year} heard of SATMAKON, as written on their HolliHop card, and how many stayed after the trial.', { year: d.year })
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Source')}</th>
              <th>{t('Came in {year}', { year: d.year })}</th>
              <th>{t('Stayed')}</th>
              <th>{t('Left after the trial')}</th>
              <th>{soFar(d) ? t('Came in the same days of {year}', { year: d.year - 1 }) : t('Came in {year}', { year: d.year - 1 })}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => (
              <tr key={`${r.kind}${r.name}`}>
                <td>{sourceName(r)}</td>
                <td className="tabular">{num(r.new)}</td>
                <td className="tabular">
                  {num(r.stayed)} ({pct(r.stayed, r.stayed + r.trial_left)}%)
                </td>
                <td className="tabular">{num(r.trial_left)}</td>
                <td className="tabular">{num(r.before)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="sat-rows">
        {rows.map((r) => (
          <div key={`${r.kind}${r.name}`} className="sat-row">
            <span className={`sat-row-name${r.kind !== 'source' ? ' faint' : ''}`}>{sourceName(r)}</span>
            <Bar
              value={r.new}
              max={max}
              color={r.kind === 'source' ? 'var(--sch-this)' : 'var(--line-strong)'}
              label={sourceName(r)}
              after={
                <span className="sch-source-after">
                  <Change now={r.new} before={r.before} when={when} />
                  {r.stayed + r.trial_left > 0 && <span className="small faint">{t('{pct}% stayed', { pct: pct(r.stayed, r.stayed + r.trial_left) })}</span>}
                </span>
              }
            />
          </div>
        ))}
      </div>
    </ChartCard>
  );
}

// ---- The week's timetable ----

function Timetable({ d }: { d: SchoolStats }) {
  const [by, setBy] = useState<'lessons' | 'students'>('students');
  const slots = d.timetable;
  // The school day; a slot HolliHop has at night is usually a typing slip,
  // so it stays in the table and is named under the grid.
  const day = slots.filter((s) => s.hour >= DAY_FROM && s.hour <= DAY_TO);
  if (day.length === 0) return null;
  const odd = slots.filter((s) => !day.includes(s)).reduce((n, s) => n + s.lessons, 0);
  const first = Math.min(...day.map((s) => s.hour));
  const lastHour = Math.max(...day.map((s) => s.hour));
  const cols = Array.from({ length: lastHour - first + 1 }, (_, i) => `${first + i}`);
  const used = [...new Set(day.map((s) => s.day))].sort();
  const rows = used.map((dd) => weekday(dd, 'short'));
  const cells: Cell[] = day.map((s) => ({
    row: used.indexOf(s.day),
    col: s.hour - first,
    value: s[by],
    title: t('{day}, {from} to {to}', { day: weekday(s.day), from: `${s.hour}:00`, to: `${s.hour}:59` }),
    lines: [tn(s.lessons, '{n} lesson starts', '{n} lessons start'), tn(s.students, '{n} student in them', '{n} students in them')],
  }));
  return (
    <ChartCard
      title={t('The week’s timetable')}
      sub={t('When lessons start on today’s timetable, by weekday and hour, and the students in them: where rooms and teachers are busiest.')}
      legend={
        <div className="seg" role="group" aria-label={t('What to count')}>
          <button type="button" className={by === 'students' ? 'on' : ''} aria-pressed={by === 'students'} onClick={() => setBy('students')}>
            {t('Students')}
          </button>
          <button type="button" className={by === 'lessons' ? 'on' : ''} aria-pressed={by === 'lessons'} onClick={() => setBy('lessons')}>
            {t('Lessons')}
          </button>
        </div>
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Day')}</th>
              <th>{t('Starts')}</th>
              <th>{t('Lessons')}</th>
              <th>{t('Students')}</th>
            </tr>
          </thead>
          <tbody>
            {slots.map((s) => (
              <tr key={`${s.day}-${s.hour}`}>
                <td>{weekday(s.day)}</td>
                <td className="tabular">{s.hour}:00</td>
                <td className="tabular">{num(s.lessons)}</td>
                <td className="tabular">{num(s.students)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <Heatmap rows={rows} cols={cols} cells={cells} label={by === 'students' ? t('Students by weekday and starting hour') : t('Lessons by weekday and starting hour')} />
      <p className="small faint sch-heat-note">
        {t('Columns are the hour a lesson starts.')}
        {odd > 0 &&
          ` ${tn(odd, '{n} lesson starts before {from} or after {to} on HolliHop’s timetable, which looks like a typing slip: see the table.', '{n} lessons start before {from} or after {to} on HolliHop’s timetable, which looks like a typing slip: see the table.', { from: `${DAY_FROM}:00`, to: `${DAY_TO}:59` })}`}
      </p>
    </ChartCard>
  );
}

// ---- How it is counted ----

/** The CRM's statuses of one kind, quoted: “УСПЕШНО (Пришел на пробный)”. */
function kinds(d: SchoolStats, kind: 'successful' | 'unsuccessful') {
  const names = d.lead_statuses.filter((s) => s.kind === kind).map((s) => quoted(s.name));
  if (names.length > 1) return t('{list} or {last}', { list: names.slice(0, -1).join(', '), last: names.at(-1)! });
  if (names.length === 1) return names[0]!;
  return kind === 'successful' ? t('a successful status') : t('an unsuccessful status');
}

function HowCounted({ d }: { d: SchoolStats }) {
  return (
    <details className="card sch-how">
      <summary>{t('How these figures are counted')}</summary>
      <ul>
        <li>{t('Everything comes from HolliHop, read about once an hour (last at {time}, {date}).', { time: clock(d.as_of), date: shortDate(d.as_of.slice(0, 10)) })}</li>
        <li>{t('Studying now is HolliHop’s status {status}. In groups means in a group’s list on that day.', { status: quoted('Занимается') })}</li>
        <li>{t('An academic hour is {minutes} minutes, one lesson. Hours taught are the lessons held (called-off ones aren’t); a lesson with two teachers counts for each.', { minutes: d.hour_minutes })}</li>
        <li>{t('Students who came are counted by when their card was made, and by what they are now: stayed (studying, finished, paused or left later) or left after the trial.')}</li>
        <li>
          {d.lead_statuses.length > 0
            ? t('Trial lessons are counted from HolliHop’s leads, by when each lead was made and its status now: {came} means they came, {missed} that they didn’t. Attendance can’t tell: a student’s first day is marked absent with a {demo} note either way.', {
                came: kinds(d, 'successful'),
                missed: kinds(d, 'unsuccessful'),
                demo: quoted('demo'),
              })
            : t('Trial lessons are counted from HolliHop’s leads, by when each lead was made and its status now. Attendance can’t tell: a student’s first day is marked absent with a {demo} note either way.', {
                demo: quoted('demo'),
              })}
        </li>
        <li>{t('HolliHop keeps no history of statuses: the day someone stopped is the end of their last group, or the day their card last changed, whichever came first.')}</li>
        <li>{t('A year is set against the same days of the year before; a student counts in the branch of their group now, else their last one.')}</li>
      </ul>
    </details>
  );
}
