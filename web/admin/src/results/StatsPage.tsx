import { Star } from 'lucide-react';
import { useId, useMemo, useState } from 'react';
import { Link } from 'react-router';

import { useMe, useSatStats, type SatBucket, type SatOverview, type SatPeriod, type SatPointsTable, type SatSitting, type SatSubject, type SatTeacherRow } from '../api/hooks';
import { isEverywhere, placeName } from '../components/PlaceFilter';
import { Empty, ErrorNotice, Loading, Notice } from '../components/ui';
import { andList, msg, num, t, tn } from '../i18n';
import { cap, dayMonth, monthShort, schoolToday, shortDate } from '../lib/dates';
import { branch, properName } from '../lib/names';
import laurel from './art/laurel.webp';
import placeholder from './art/placeholder.jpg';
import stage from './art/stage.webp';
import { ChartCard, Columns, fill, Legend, StackBar, useTip, type Column } from './charts';
import { compareIn, compareLabel, compareWith, PeriodBar, periodPhrase, periodTitle, sittingName, SUBJECT, SUBJECT_SHORT, thisYear, usePeriod } from './common';

// The statistics (spec 37.7), for the CEO first: on a phone as much as a
// laptop, in plain words and pictures. The year so far against the same
// days a year earlier, the teachers on a podium with their portraits (spec
// 37.10) ranked by points (overall, Math, Reading and Writing), how high the
// students scored, year by year, then where and when, and the best results.
// The place filter (spec 38.5) narrows every figure to a department, a
// region or a branch. The header and the podium stay dark in both themes,
// like the portraits' studio.

const LIST = 12; // teachers after the podium shown at first

export function SatStatsPage() {
  const [period, setPeriod, search] = usePeriod();
  const stats = useSatStats(period);
  const me = useMe().data;
  const d = stats.data;
  return (
    <div className="stack sat-page">
      <Hero period={period} d={d} onChange={setPeriod} />
      {stats.isPending ? (
        <Loading />
      ) : stats.isError ? (
        <ErrorNotice error={stats.error} />
      ) : (
        <div className={`stack${stats.isPlaceholderData ? ' sat-refetching' : ''}`}>
          {d!.review > 0 && (
            <Notice tone="warning">
              {tn(d!.review, '{n} certificate waits for a person before it counts.', '{n} certificates wait for a person before they count.')}{' '}
              <Link to="/results/certificates?status=review">{tn(d!.review, 'Check it', 'Check them')}</Link>
            </Notice>
          )}
          {d!.bands.students === 0 && d!.totals.results === 0 ? (
            <div className="card">
              <Empty>
                {noResults(period, isEverywhere(d!.place) ? '' : placeName(d!.place, d!.places))}
                {me?.rights.includes('results_settings') && d!.statuses.counted === 0 && ` ${t('Once the history is imported and the bot collects new ones, they show here.')}`}
              </Empty>
            </div>
          ) : (
            <Overview d={d!} search={search} period={period} />
          )}
        </div>
      )}
    </div>
  );
}

/** "No results in 2025.", "No results yet for Novza." */
function noResults(p: SatPeriod, place: string): string {
  const when = periodPhrase(p);
  if (when === null) return place ? t('No results yet for {place}.', { place }) : t('No results yet.');
  return place ? t('No results {period} for {place}.', { period: when, place }) : t('No results {period}.', { period: when });
}

// ---- The header: the period, its four figures and last year's ----

function Hero({ period, d, onChange }: { period: SatPeriod; d: SatOverview | undefined; onChange: (next: Partial<SatPeriod>) => void }) {
  const where = d ? placeName(d.place, d.places) : '';
  const title = periodTitle(period);
  return (
    <section className="sat-hero" style={{ backgroundImage: `url(${laurel})` }}>
      <div className="sat-hero-text">
        <p className="sat-eyebrow">{where ? t('SATMAKON students’ SAT results, {place}', { place: where }) : t('SATMAKON students’ SAT results')}</p>
        <h1>{/^\d{4}$/.test(title) && period.to === thisYear().to ? t('{year} so far', { year: title }) : title}</h1>
        <p className="sat-hero-sub">{heroSub(period, d)}</p>
      </div>
      <PeriodBar dark period={period} onChange={onChange} places={d?.places} shown={d?.place} years={d?.years.map((y) => y.year) ?? []} />
      {d && (d.bands.students > 0 || d.totals.results > 0) && <Headline d={d} />}
    </section>
  );
}

function heroSub(p: SatPeriod, d: SatOverview | undefined): string {
  const c = d?.compare;
  const vs = c ? compareWith(c) : '';
  if (!p.from && !p.to) {
    const first = d?.years[0]?.year;
    return first ? t('Every result since {year}.', { year: first }) : t('Every result.');
  }
  const y = p.from.slice(0, 4);
  if (p.from === `${y}-01-01` && p.to === `${y}-12-31`) return vs ? t('The whole year, {compare}.', { compare: vs }) : t('The whole year.');
  if (p.from === `${y}-01-01` && p.to === schoolToday())
    return vs ? t('1 January to {date}, {compare}.', { date: dayMonth(p.to), compare: vs }) : t('1 January to {date}.', { date: dayMonth(p.to) });
  const when = cap(periodPhrase(p) ?? '');
  return vs ? `${when}, ${vs}.` : `${when}.`;
}

function Headline({ d }: { d: SatOverview }) {
  const c = d.compare;
  const of = c ? compareIn(c) : '';
  return (
    <div className="sat-headline">
      <Figure value={d.bands.students} label={tn(d.bands.students, 'student got their SAT scores', 'students got their SAT scores')} before={c?.bands.students} of={of} />
      <Figure value={d.bands.total[0]?.count ?? 0} label={t('scored 1500 or more')} before={c?.bands.total[0]?.count} of={of} />
      <Figure value={d.bands.average} label={t('average total score')} before={c?.bands.average} of={of} />
      <Figure value={d.totals.perfect} label={tn(d.totals.perfect, 'perfect 800', 'perfect 800s')} before={c?.totals.perfect} of={of} />
    </div>
  );
}

function Figure({ value, label, before, of }: { value: number; label: string; before?: number; of: string }) {
  return (
    <div className="sat-figure">
      <b className="tabular">{num(value)}</b>
      <span className="sat-figure-label">{label}</span>
      {before !== undefined && (
        <span className="sat-figure-then">
          <Change now={value} before={before} of={of} />
          <span>{t('{value} {when}', { value: num(before), when: of })}</span>
        </span>
      )}
    </div>
  );
}

/**
 * Up, down or the same against the comparison, as an arrow, a figure and
 * words for screen readers. `of` ends a phrase: "in 2025" (compareIn).
 */
export function Change({ now, before, of }: { now: number; before: number | null | undefined; of: string }) {
  if (before === null || before === undefined) return null;
  const diff = Math.round((now - before) * 100) / 100;
  const way = diff > 0 ? 'up' : diff < 0 ? 'down' : 'same';
  const vars = { diff: pts(Math.abs(diff)), before: pts(before), when: of };
  const words =
    diff === 0 ? t('the same as {when} ({before})', vars) : diff > 0 ? t('up {diff} from {before} {when}', vars) : t('down {diff} from {before} {when}', vars);
  return (
    <span className={`sat-change ${way}`} title={words}>
      <span aria-hidden>
        {diff > 0 ? '▲' : diff < 0 ? '▼' : '='} {diff === 0 ? t('same|change') : pts(Math.abs(diff))}
      </span>
      <span className="visually-hidden">{words}</span>
    </span>
  );
}

// ---- The page ----

function Overview({ d, search, period }: { d: SatOverview; search: string; period: SatPeriod }) {
  const of = d.compare ? compareIn(d.compare) : '';
  const href = (id: number) => `/results/teachers/${id}${search ? `?${search}` : ''}`;
  return (
    <>
      {d.teachers.length > 0 && <Rating d={d} of={of} href={href} />}
      <BandsCard d={d} period={period} />
      {d.years.length > 0 && <Years years={d.years} />}
      <div className="sat-pair">
        <Branches rows={d.branches} of={of} everywhere={isEverywhere(d.place)} />
        <Sittings sittings={d.sittings} />
      </div>
      <Best rows={d.top} />
      <section className="stack" style={{ gap: 12 }}>
        <div>
          <h2>{t('Every top score')}</h2>
          <p className="small muted">{t('The scores that earn points: Math from {math}, Reading and Writing from {english}.', { math: d.thresholds.math, english: d.thresholds.english })}</p>
        </div>
        <div className="sat-pair">
          <Scores subject="math" buckets={d.scores.math} />
          <Scores subject="english" buckets={d.scores.english} />
        </div>
      </section>
      <HowItWorks table={d.points_table} noTeacher={d.totals.no_teacher} />
    </>
  );
}

/** A teacher's portrait (the office's, else their own photo), or the studio's silhouette. */
function Portrait({ t }: { t: SatTeacherRow }) {
  return <img className="sat-portrait" src={t.photo_url ?? placeholder} alt="" loading="lazy" decoding="async" />;
}


/** Points as people write them: "6", "2.5", "12.75" ("2,5" in Russian and Uzbek). */
export const pts = (n: number) => num(n, { maximumFractionDigits: 2 });

/** An average with one decimal: "1432.5". */
export const oneDecimal = (n: number) => num(n, { minimumFractionDigits: 1, maximumFractionDigits: 1 });

/** "Math 6, R&W 2": a teacher's top scores by subject. */
const split = (x: { math: number; english: number }) =>
  [x.math > 0 && `${t(SUBJECT_SHORT.math)} ${x.math}`, x.english > 0 && `${SUBJECT_SHORT.english} ${x.english}`].filter(Boolean).join(', ');

// ---- The rating: overall, and Math's and Reading and Writing's apart ----

type Board = 'all' | SatSubject;
const BOARD: Record<Board, string> = { all: msg('Overall'), math: msg('Math'), english: msg('Reading and Writing') };

/** Each board's sentences whole, since Russian and Uzbek inflect the subject's name. */
const BOARD_WORDS: Record<Board, { help: string; none: string; rest: string; sub: string }> = {
  all: {
    help: msg('Ranked by points: each student’s best score in a subject earns its teacher the points of the table below, a higher score more.'),
    none: msg('No points yet in this period.'),
    rest: msg('Everyone else on the board'),
    sub: msg('Points of each teacher’s students, the bar by subject.'),
  },
  math: {
    help: msg('Ranked by their students’ Math points alone.'),
    none: msg('No Math points yet in this period.'),
    rest: msg('Everyone else in Math'),
    sub: msg('Math points of each teacher’s students, the bar by subject.'),
  },
  english: {
    help: msg('Ranked by their students’ Reading and Writing points alone.'),
    none: msg('No Reading and Writing points yet in this period.'),
    rest: msg('Everyone else in Reading and Writing'),
    sub: msg('Reading and Writing points of each teacher’s students, the bar by subject.'),
  },
};

const pointsOf = (t: SatTeacherRow, b: Board) => (b === 'all' ? t.points : b === 'math' ? t.math_points : t.english_points);
const scoresOf = (t: SatTeacherRow, b: Board) => (b === 'all' ? t.total : t[b]);
const beforeOf = (t: SatTeacherRow, b: Board) => (t.before_points ? (b === 'all' ? t.before_points.points : t.before_points[b]) : null);

/** The teachers on one board, as the API ranks them: points, then top scores, the best score and the name. */
function ranked(rows: SatTeacherRow[], b: Board): SatTeacherRow[] {
  return rows
    .filter((t) => pointsOf(t, b) > 0)
    .sort((x, y) => pointsOf(y, b) - pointsOf(x, b) || scoresOf(y, b) - scoresOf(x, b) || y.best - x.best || x.name.localeCompare(y.name));
}

function Rating({ d, of, href }: { d: SatOverview; of: string; href: (id: number) => string }) {
  const [board, setBoard] = useState<Board>('all');
  const rows = useMemo(() => ranked(d.teachers, board), [d.teachers, board]);
  return (
    <>
      <Podium rows={rows.slice(0, 3)} board={board} onBoard={setBoard} of={of} href={href} />
      {rows.length > 3 && <Ranks rows={rows} board={board} of={of} href={href} />}
    </>
  );
}

function Podium({ rows, board, onBoard, of, href }: { rows: SatTeacherRow[]; board: Board; onBoard: (b: Board) => void; of: string; href: (id: number) => string }) {
  // Second, first, third: the winner in the middle.
  const order = rows.length === 3 ? [1, 0, 2] : rows.length === 2 ? [1, 0] : rows.length === 1 ? [0] : [];
  return (
    <section className="sat-stage" style={{ backgroundImage: `url(${stage})` }} aria-labelledby="sat-podium">
      <div className="sat-stage-head">
        <h2 id="sat-podium">{t('The top teachers')}</h2>
        <p>{t(BOARD_WORDS[board].help)}</p>
      </div>
      <div className="toolbar sat-filters on-dark sat-boards">
        <div className="seg" role="group" aria-label={t('Rating')}>
          {(['all', 'math', 'english'] as const).map((b) => (
            <button key={b} type="button" className={board === b ? 'on' : ''} aria-pressed={board === b} onClick={() => onBoard(b)}>
              {t(BOARD[b])}
            </button>
          ))}
        </div>
      </div>
      {rows.length === 0 ? (
        <p className="sat-stage-none">{t(BOARD_WORDS[board].none)}</p>
      ) : (
        <ol className={`sat-podium n${rows.length}`}>
          {order.map((i) => {
            const x = rows[i]!;
            const n = scoresOf(x, board);
            return (
              <li key={x.id} className={`sat-place p${i + 1}`}>
                <Link to={href(x.id)} className="sat-place-card">
                  <span className="sat-place-frame">
                    <Portrait t={x} />
                    <span className="sat-medal" aria-label={t('Place {n}', { n: i + 1 })}>
                      {i + 1}
                    </span>
                  </span>
                  <b className="sat-place-name">{x.name}</b>
                  <span className="sat-place-count">
                    <b className="tabular">{pts(pointsOf(x, board))}</b> {tn(pointsOf(x, board), 'point', 'points')}
                  </span>
                  <span className="sat-place-split">{board === 'all' ? split(x) : tn(n, '{n} top score', '{n} top scores')}</span>
                  {beforeOf(x, board) !== null && <Change now={pointsOf(x, board)} before={beforeOf(x, board)} of={of} />}
                </Link>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

function Ranks({ rows, board, of, href }: { rows: SatTeacherRow[]; board: Board; of: string; href: (id: number) => string }) {
  const [all, setAll] = useState(false);
  const rest = rows.slice(3);
  const shown = all ? rest : rest.slice(0, LIST);
  const max = Math.max(1, ...rows.map((t) => pointsOf(t, board)));
  const compares = rows[0]?.before_points !== null;
  const subjects: SatSubject[] = board === 'all' ? ['math', 'english'] : [board];
  return (
    <ChartCard
      title={t(BOARD_WORDS[board].rest)}
      sub={`${t(BOARD_WORDS[board].sub)} ${t('A student taught both subjects by one teacher earns them both. The table has every teacher.')}`}
      legend={<Legend subjects={subjects} />}
      table={
        <table>
          <thead>
            <tr>
              <th className="num">#</th>
              <th>{t('Teacher')}</th>
              <th>{t('Branches')}</th>
              <th className="num">{t('Points|teacher')}</th>
              {board === 'all' && <th className="num">{t('Math points')}</th>}
              {board === 'all' && <th className="num">{t('R&W points')}</th>}
              {compares && <th className="num">{t('Before')}</th>}
              {board !== 'english' && <th className="num">{t('Math top scores')}</th>}
              {board !== 'math' && <th className="num">{t('R&W top scores')}</th>}
              <th className="num">{t('Best')}</th>
              <th className="num">{t('Average')}</th>
              <th className="num">{t('800s')}</th>
              <th>{t('Latest')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((t, i) => (
              <tr key={t.id}>
                <td className="num">{i + 1}</td>
                <td>
                  <Link to={href(t.id)}>{t.name}</Link>
                </td>
                <td className="small">{t.offices.map(branch).join(', ')}</td>
                <td className="num">
                  <b>{pts(pointsOf(t, board))}</b>
                </td>
                {board === 'all' && <td className="num">{pts(t.math_points)}</td>}
                {board === 'all' && <td className="num">{pts(t.english_points)}</td>}
                {compares && <td className="num">{beforeOf(t, board) === null ? '' : pts(beforeOf(t, board)!)}</td>}
                {board !== 'english' && <td className="num">{t.math}</td>}
                {board !== 'math' && <td className="num">{t.english}</td>}
                <td className="num">{t.best}</td>
                <td className="num">{oneDecimal(t.average)}</td>
                <td className="num">{t.perfect}</td>
                <td className="nowrap">{t.last ? sittingName(t.last) : ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <ol className="sat-ranks">
        {shown.map((x, k) => (
          <li key={x.id}>
            <Link to={href(x.id)} className="sat-rank-row">
              <span className="sat-rank tabular">{k + 4}</span>
              <Portrait t={x} />
              <span className="sat-who-text">
                <b>{x.name}</b>
                <span className="small muted">
                  {x.offices.map(branch).join(', ')}
                  {!x.employed && <span className="chip plain sat-left">{t('Left|teacher')}</span>}
                </span>
              </span>
              <StackBar
                values={board === 'all' ? { math: x.math_points, english: x.english_points } : { [board]: pointsOf(x, board) }}
                max={max}
                title={t('{name}, points', { name: x.name })}
                shown={pts(pointsOf(x, board))}
              />
              <span className="sat-rank-change">{beforeOf(x, board) !== null && <Change now={pointsOf(x, board)} before={beforeOf(x, board)} of={of} />}</span>
            </Link>
          </li>
        ))}
      </ol>
      {rest.length > LIST && (
        <button type="button" className="btn secondary small sat-more" onClick={() => setAll(!all)}>
          {all ? t('Show fewer') : t('Show all {n} teachers', { n: num(rows.length) })}
        </button>
      )}
    </ChartCard>
  );
}

/** The points table, as the settings keep it: the rules of the rating in plain view. */
function HowItWorks({ table, noTeacher }: { table: SatPointsTable; noTeacher: number }) {
  const list = (subject: SatSubject) => (
    <div className="sat-rule">
      <h3>
        <i style={{ background: fill(subject) }} aria-hidden />
        {t(SUBJECT[subject])}
      </h3>
      <ol className="sat-rule-steps">
        {table[subject].map((r) => (
          <li key={r.score}>
            <b className="tabular">{r.score}</b>
            <span className="tabular">{pts(r.points)}</span>
          </li>
        ))}
      </ol>
    </div>
  );
  return (
    <section className="card sat-card" aria-labelledby="sat-how">
      <div>
        <h2 id="sat-how">{t('How the rating works')}</h2>
        <p className="small muted">
          {t(
            'Each student’s best score in a subject in the period earns the points below for the teacher who taught it, and for the place where they studied. A score between two rows earns the lower row’s points; below the first row, none. The Math and Reading and Writing ratings count that subject alone.',
          )}
          {noTeacher > 0 &&
            ` ${tn(
              noTeacher,
              '{n} subject counted with no teacher (Online students no teacher’s account sent) counts for the place only.',
              '{n} subjects counted with no teacher (Online students no teacher’s account sent) count for the place only.',
            )}`}{' '}
          {t('The points are set in Results settings.')}
        </p>
      </div>
      <div className="sat-pair">
        {list('english')}
        {list('math')}
      </div>
    </section>
  );
}

// ---- How high the students scored ----

type Which = 'total' | SatSubject;
const WHICH: Record<Which, string> = { total: msg('Total|score'), math: msg('Math'), english: msg('Reading and Writing') };
const WHICH_SUB: Record<Which, string> = {
  total: msg('Every student with a result of ours, by their best total out of 1600.'),
  math: msg('Every student taught Math by us, by their best Math score out of 800.'),
  english: msg('Every student taught Reading and Writing by us, by their best Reading and Writing score out of 800.'),
};
const bandColor = (w: Which) => (w === 'total' ? 'var(--sat-total)' : fill(w));

function bandName(b: { from: number; to: number }, w: Which): string {
  if (b.from === b.to) return String(b.from);
  if (b.from === (w === 'total' ? 400 : 200)) return t('Below {n}', { n: b.to + 10 });
  return `${b.from}–${b.to}`;
}

function BandsCard({ d, period }: { d: SatOverview; period: SatPeriod }) {
  const [which, setWhich] = useState<Which>('total');
  const tip = useTip();
  const rows = d.bands[which];
  const before = d.compare?.bands[which];
  const of = d.compare ? compareIn(d.compare) : '';
  const then = d.compare ? compareLabel(d.compare) : '';
  const n = rows.reduce((s, b) => s + b.count, 0);
  const max = Math.max(1, ...rows.map((b) => b.count), ...(before ?? []).map((b) => b.count));
  const now = periodTitle(period);
  const nowLabel = /^\d{4}$/.test(now) && period.to === thisYear().to ? t('{year} so far', { year: now }) : now;
  return (
    <ChartCard
      title={t('How high our students scored')}
      sub={t(WHICH_SUB[which])}
      legend={
        <div className="sat-legend">
          <span>
            <i style={{ background: bandColor(which) }} aria-hidden />
            {nowLabel}
          </span>
          {before && (
            <span>
              <i className="sat-ghost-swatch" aria-hidden />
              {then}
            </span>
          )}
        </div>
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{t(WHICH[which])}</th>
              <th className="num">{t('Students')}</th>
              <th className="num">{t('Share')}</th>
              {before && <th className="num">{then}</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((b, i) => (
              <tr key={b.from}>
                <td>{bandName(b, which)}</td>
                <td className="num">{b.count}</td>
                <td className="num">{n ? `${Math.round((b.count / n) * 100)}%` : ''}</td>
                {before && <td className="num">{before[i]?.count ?? 0}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="seg sat-which" role="group" aria-label={t('Which score')}>
        {(['total', 'math', 'english'] as const).map((w) => (
          <button key={w} type="button" className={which === w ? 'on' : ''} aria-pressed={which === w} onClick={() => setWhich(w)}>
            {t(WHICH[w])}
          </button>
        ))}
      </div>
      <div className="sat-chart" onPointerLeave={tip.hide}>
        <ul className="sat-bands">
          {rows.map((b, i) => {
            const prev = before?.[i]?.count;
            const share = n ? Math.round((b.count / n) * 100) : 0;
            const lines = [
              { key: 'now', value: String(b.count), label: `${nowLabel}, ${share}%`, color: bandColor(which) },
              ...(prev !== undefined ? [{ key: 'then', value: String(prev), label: then, color: 'var(--text-3)' }] : []),
            ];
            const show = (el: Element, x: number, y: number) => tip.at(el, x, y, `${t(WHICH[which])} ${bandName(b, which)}`, lines);
            return (
              <li
                key={b.from}
                className="sat-band"
                tabIndex={0}
                aria-label={`${bandName(b, which)}: ${tn(b.count, '{n} student', '{n} students')}, ${share}%${prev !== undefined ? `; ${t('{value} {when}', { value: prev, when: of })}` : ''}`}
                onPointerMove={(e) => show(e.currentTarget, e.clientX, e.clientY)}
                onFocus={(e) => {
                  const r = e.currentTarget.getBoundingClientRect();
                  show(e.currentTarget, r.left + r.width / 2, r.top + r.height / 2);
                }}
                onBlur={tip.hide}>
                <span className={`sat-band-name${i === 0 ? ' top' : ''}`}>{bandName(b, which)}</span>
                <span className="sat-band-bars">
                  <span className="sat-band-now">
                    <span className="sat-band-fill" style={{ width: `${(b.count / max) * 100}%`, background: bandColor(which) }} />
                    <b className="tabular">{b.count}</b>
                    <span className="sat-band-share">{share}%</span>
                  </span>
                  {prev !== undefined && (
                    <span className="sat-band-then" aria-hidden>
                      <span style={{ width: `${(prev / max) * 100}%` }} />
                    </span>
                  )}
                </span>
                <span className="sat-band-change">{prev !== undefined && <Change now={b.count} before={prev} of={of} />}</span>
              </li>
            );
          })}
        </ul>
        {tip.view}
      </div>
    </ChartCard>
  );
}

// ---- Year by year ----

function Years({ years }: { years: SatOverview['years'] }) {
  const max = Math.max(1, ...years.map((y) => y.students));
  const current = Number(schoolToday().slice(0, 4));
  return (
    <section className="card sat-card" aria-labelledby="sat-years">
      <div>
        <h2 id="sat-years">{t('Year by year')}</h2>
        <p className="small muted">{t('Each calendar year, every student with a result of ours; in colour, those who scored 1500 or more.')}</p>
      </div>
      <div className="sat-years">
        {[...years].reverse().map((y) => (
          <div key={y.year} className="sat-year">
            <span className="sat-year-name">
              {y.year}
              {y.year === current && <span className="small muted"> {t('so far')}</span>}
            </span>
            <b className="tabular">{num(y.students)}</b>
            <span className="small muted">{tn(y.students, 'student', 'students')}</span>
            <span
              className="sat-year-bar"
              role="img"
              aria-label={tn(y.students, '{n} student, {top} of them 1500 or more', '{n} students, {top} of them 1500 or more', { top: num(y.top) })}>
              <span style={{ width: `${(y.students / max) * 100}%` }}>
                <span style={{ width: `${y.students ? (y.top / y.students) * 100 : 0}%` }} />
              </span>
            </span>
            <dl className="sat-year-facts">
              <div>
                <dt>{t('1500 or more')}</dt>
                <dd className="tabular">{y.top}</dd>
              </div>
              <div>
                <dt>{t('Average total')}</dt>
                <dd className="tabular">{num(y.average)}</dd>
              </div>
              <div>
                <dt>{t('Perfect 800s')}</dt>
                <dd className="tabular">{y.perfect}</dd>
              </div>
              <div>
                <dt>{t('Top scores')}</dt>
                <dd className="tabular">{y.math + y.english}</dd>
              </div>
              <div>
                <dt>{t('Points|teacher')}</dt>
                <dd className="tabular">{pts(y.points)}</dd>
              </div>
            </dl>
          </div>
        ))}
      </div>
    </section>
  );
}

// ---- Where and when ----

type PlaceRow = SatOverview['branches'][number];

/** "Novza, Tashkent", "Online": a place row's name and where it is. */
const rowName = (b: PlaceRow) => (b.department === 'online' ? t('Online') : branch(b.name));

function Branches({ rows, of, everywhere }: { rows: SatOverview['branches']; of: string; everywhere: boolean }) {
  const max = Math.max(1, ...rows.map((b) => b.points));
  const compares = rows[0]?.before_points !== null && rows.length > 0;
  const noTeacher = rows.some((b) => b.no_teacher > 0);
  return (
    <ChartCard
      title={everywhere ? t('By place') : t('By branch')}
      sub={t('Points by where the students studied, the bar by top scores in each subject. Online is the Online department.')}
      legend={<Legend />}
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Place|where')}</th>
              <th>{t('Region')}</th>
              <th className="num">{t('Points|teacher')}</th>
              {compares && <th className="num">{t('Before')}</th>}
              <th className="num">{t('Math')}</th>
              <th className="num">{'R&W'}</th>
              {noTeacher && <th className="num">{t('No teacher')}</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((b) => (
              <tr key={b.id}>
                <td>{rowName(b)}</td>
                <td>{b.department === 'online' ? '' : b.region || t('Not placed yet')}</td>
                <td className="num">
                  <b>{pts(b.points)}</b>
                </td>
                {compares && <td className="num">{b.before_points === null ? '' : pts(b.before_points)}</td>}
                <td className="num">{b.math}</td>
                <td className="num">{b.english}</td>
                {noTeacher && <td className="num">{b.no_teacher}</td>}
              </tr>
            ))}
          </tbody>
        </table>
      }>
      {rows.length === 0 ? (
        <Empty>{t('No branch named yet.')}</Empty>
      ) : (
        <div className="sat-rows">
          {rows.map((b) => (
            <div key={b.id} className="sat-row with-change">
              <span className="sat-row-name">
                {rowName(b)}
                {b.department === 'offline' && <small className="sat-row-where">{b.region || t('No region yet')}</small>}
              </span>
              <span className="sat-place-bar" style={{ width: `${Math.max(2, (b.points / max) * 100)}%` }}>
                <StackBar
                  values={{ math: b.math, english: b.english }}
                  max={b.math + b.english}
                  title={t('{place}, top scores', { place: rowName(b) })}
                  shown={t('{n} pts', { n: pts(b.points) })}
                />
              </span>
              <span>{b.before_points !== null && <Change now={b.points} before={b.before_points} of={of} />}</span>
            </div>
          ))}
        </div>
      )}
    </ChartCard>
  );
}

/** The sittings as columns: the month, and the year under its first sitting. */
export function sittingColumns(sittings: SatSitting[]): Column[] {
  return sittings.map((s, i) => {
    const year = s.date.slice(0, 4);
    const first = sittings[i - 1]?.date.slice(0, 4) !== year;
    return { key: s.date, tick: [monthShort(s.date), first ? year : undefined], title: sittingName(s.date), values: { math: s.math, english: s.english } };
  });
}

function Sittings({ sittings }: { sittings: SatSitting[] }) {
  return (
    <ChartCard
      title={t('By SAT date')}
      sub={t('Top scores at each sitting.')}
      legend={<Legend />}
      table={
        <table>
          <thead>
            <tr>
              <th>{t('Sitting')}</th>
              <th className="num">{t('Math')}</th>
              <th className="num">{'R&W'}</th>
              <th className="num">{t('Together')}</th>
            </tr>
          </thead>
          <tbody>
            {[...sittings].reverse().map((s) => (
              <tr key={s.date}>
                <td>
                  {sittingName(s.date)} <span className="faint small">{shortDate(s.date)}</span>
                </td>
                <td className="num">{s.math}</td>
                <td className="num">{s.english}</td>
                <td className="num">{s.math + s.english}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <Columns columns={sittingColumns(sittings)} label={t('Top scores at each sitting, Math and Reading and Writing')} />
    </ChartCard>
  );
}

// ---- The best results: the school's honour board ----

type Top = SatOverview['top'][number];

/** The best results as a school's honour board: gold lettering on a dark
 * board, the first place in a laurel wreath between the portraits of who
 * taught them, then every other name on its line with their teachers' faces.
 * Places are shared on equal totals (1, 2, 2, 4). */
function Best({ rows }: { rows: SatOverview['top'] }) {
  if (rows.length === 0) return null;
  const places = rows.map((r) => 1 + rows.filter((x) => x.total > r.total).length);
  const first = rows.filter((_, i) => places[i] === 1);
  const rest = rows.slice(first.length);
  return (
    <section className="sat-board" aria-labelledby="sat-best">
      <header className="sat-board-head">
        <p className="sat-eyebrow">{t('Honour board')}</p>
        <h2 id="sat-best">{t('The best results')}</h2>
        <p>{t('The highest totals among the top scores, and who taught them.')}</p>
      </header>
      <ol className="sat-board-first" aria-label={t('First place')}>
        {first.map((r) => (
          <li key={r.result_id}>
            <Champion r={r} />
          </li>
        ))}
      </ol>
      {rest.length > 0 && (
        <ol className={`sat-board-list${rest.length > 5 ? ' two' : ''}`} aria-label={t('The next places')}>
          {rest.map((r, i) => (
            <li key={r.result_id}>
              <Honour r={r} place={places[first.length + i] ?? first.length + i + 1} />
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

/** The first place: the total inside the wreath, the name under it, and a
 * teacher at each side (R&W on the left, Math on the right; one teacher of
 * both stands at the right). */
function Champion({ r }: { r: Top }) {
  const teachers = byTeacher(r, true);
  // One teacher stands at the left, and the section scores face them at the
  // right in an arch of the same shape, so the wreath keeps both sides.
  const one = teachers.length <= 1;
  const [left, right] = teachers.length === 2 ? teachers : [teachers[0], undefined];
  const side = (x: Teacher | undefined, at: 'left' | 'right') =>
    x && (
      <span className={`sat-champion-teacher ${at}`}>
        <img src={x.photo_url ?? placeholder} alt="" loading="lazy" decoding="async" />
        <b>{properName(x.name)}</b>
        <small>{taughtLine(x)}</small>
      </span>
    );
  return (
    <Link to={`/results/certificates/${r.result_id}`} className={`sat-champion${one ? ' one' : ''}`}>
      {side(left, 'left')}
      <span className="sat-champion-centre">
        <span className="sat-champion-crown">
          <Laurel />
          <span className="sat-champion-total tabular">{r.total}</span>
          <span className="sat-champion-medal" aria-hidden="true">
            1
          </span>
        </span>
        <span className="sat-champion-name">{properName(r.student)}</span>
        {one ? <span className="sat-board-sections">{sittingName(r.date)}</span> : <Sections r={r} />}
      </span>
      {one ? <SectionArch r={r} /> : side(right, 'right')}
    </Link>
  );
}

/** The champion's two section scores in an arch like a teacher's portrait. */
function SectionArch({ r }: { r: Top }) {
  const part = (label: string, score: number) => (
    <span className={`sat-arch-part${score === 800 ? ' perfect' : ''}`} title={score === 800 ? t('A perfect 800') : undefined}>
      <b className="tabular">
        {score === 800 && <Star aria-hidden="true" />}
        {score}
      </b>
      <small>{label}</small>
    </span>
  );
  return (
    <span className="sat-champion-teacher right">
      <span className="sat-arch">
        {part(t('Reading and Writing'), r.reading_writing)}
        <i aria-hidden="true" />
        {part(t('Math'), r.math)}
      </span>
      <b>{t('Section scores')}</b>
      <small>{t('Out of 800 each')}</small>
    </span>
  );
}

/** A laurel wreath in the board's gold, drawn here: two branches of paired
 * leaves along an ellipse, from the stems at the bottom to the open top. */
function Laurel() {
  const gold = useId();
  const [cx, cy, rx, ry] = [200, 118, 168, 100];
  const at = (deg: number) => {
    const th = (deg * Math.PI) / 180;
    // The branch's direction there, in degrees, as it climbs.
    const tangent = (Math.atan2(ry * Math.cos(th), -rx * Math.sin(th)) * 180) / Math.PI;
    return { x: cx + rx * Math.cos(th), y: cy + ry * Math.sin(th), tangent };
  };
  const [from, to, n] = [97, 242, 12];
  const leaves = Array.from({ length: n }, (_, i) => {
    const p = at(from + ((to - from) * (i + 0.6)) / n);
    const s = 1 - (0.4 * i) / n;
    return [
      { ...p, turn: p.tangent - 40, s },
      { ...p, turn: p.tangent + 36, s: s * 0.86 },
    ];
  }).flat();
  const tip = at(to);
  leaves.push({ ...tip, turn: tip.tangent, s: 0.62 });
  const start = at(from);
  const stem = `M${start.x} ${start.y}A${rx} ${ry} 0 0 1 ${tip.x} ${tip.y}`;
  const branch = (
    <>
      <path d={stem} fill="none" stroke={`url(#${gold})`} strokeWidth="2.2" strokeLinecap="round" />
      {leaves.map((l, i) => (
        <path
          key={i}
          d="M0 0C7.5-7 7.5-21 0-30C-7.5-21-7.5-7 0 0Z"
          transform={`translate(${l.x.toFixed(1)} ${l.y.toFixed(1)}) rotate(${(l.turn + 90).toFixed(1)}) scale(${l.s.toFixed(2)})`}
        />
      ))}
    </>
  );
  return (
    <svg className="sat-laurel" viewBox="0 0 400 240" aria-hidden="true">
      <defs>
        <linearGradient id={gold} x1="0" y1="0" x2="0" y2="240" gradientUnits="userSpaceOnUse">
          <stop offset="0" stopColor="#f8e3a0" />
          <stop offset="0.55" stopColor="#dcb65c" />
          <stop offset="1" stopColor="#94701f" />
        </linearGradient>
      </defs>
      <g fill={`url(#${gold})`}>
        {branch}
        <g transform="translate(400 0) scale(-1 1)">{branch}</g>
      </g>
    </svg>
  );
}

function Honour({ r, place }: { r: Top; place: number }) {
  const teachers = byTeacher(r);
  return (
    <Link to={`/results/certificates/${r.result_id}`} className={`sat-honour${place <= 3 ? ` m${place}` : ''}`}>
      <span className="sat-honour-place" aria-label={t('Place {n}', { n: place })}>
        {place}
      </span>
      <span className="sat-honour-total tabular">{r.total}</span>
      <span className="sat-honour-who">
        <b>{properName(r.student)}</b>
        <Sections r={r} />
      </span>
      {teachers.length > 0 && (
        <span className="sat-honour-teachers">
          <span className="sat-honour-faces" aria-hidden="true">
            {teachers.map((x) => (
              <img key={x.id} src={x.photo_url ?? placeholder} alt="" loading="lazy" decoding="async" />
            ))}
          </span>
          <span className="sat-honour-names">
            {teachers.map((x) => (
              <span key={x.id}>
                {properName(x.name)} <small>{subjectsLabel(x)}</small>
              </span>
            ))}
          </span>
        </span>
      )}
    </Link>
  );
}

/** "R&W 790, Math 800, October 2026", a perfect 800 starred. */
function Sections({ r }: { r: Top }) {
  const part = (label: string, score: number) => (
    <span className={score === 800 ? 'perfect' : undefined} title={score === 800 ? t('A perfect 800') : undefined}>
      {score === 800 && <Star aria-hidden="true" />}
      {label} {score}
    </span>
  );
  return (
    <span className="sat-board-sections">
      {part('R&W', r.reading_writing)}
      {part(t('Math'), r.math)}
      <span>{sittingName(r.date)}</span>
    </span>
  );
}

type Teacher = { id: number; name: string; photo_url: string | null; subjects: SatSubject[]; with: string[] };

/** "R&W and Math", "Math", "R&W": what a teacher taught the student. */
const subjectsLabel = (x: Teacher) => (x.subjects.length === 2 ? t('R&W and Math') : t(SUBJECT_SHORT[x.subjects[0] ?? 'math']));

/** "Taught Math with Aziz Karimov": under a teacher at the champion's side. */
function taughtLine(x: Teacher): string {
  const names = andList(x.with.map(properName));
  const s = x.subjects.length === 2 ? 'both' : (x.subjects[0] ?? 'math');
  if (s === 'both') return names ? t('Taught R&W and Math with {names}', { names }) : t('Taught R&W and Math');
  if (s === 'math') return names ? t('Taught Math with {names}', { names }) : t('Taught Math');
  return names ? t('Taught R&W with {names}', { names }) : t('Taught R&W');
}

/**
 * A result's teachers, each once with the subjects they taught. A subject
 * split between teachers (spec 37.8) has them all, or with lead only the
 * one with the biggest share, the others named as `with`: the champion's
 * wreath has a side for each subject.
 */
function byTeacher(r: Top, lead = false): Teacher[] {
  const out: Teacher[] = [];
  const first = new Map<SatSubject, Top['taught'][number]>();
  if (lead)
    for (const t of r.taught) {
      const had = first.get(t.subject);
      if (t.id !== 0 && (!had || t.points > had.points)) first.set(t.subject, t);
    }
  for (const t of r.taught) {
    if (t.id === 0) continue; // counted for its place with no teacher
    const top = first.get(t.subject);
    if (lead && top && top.id !== t.id) continue;
    const others = lead ? r.taught.filter((o) => o.subject === t.subject && o.id !== 0 && o.id !== t.id).map((o) => o.name) : [];
    const had = out.find((x) => x.id === t.id);
    if (had) {
      had.subjects.push(t.subject);
      had.with.push(...others.filter((n) => !had.with.includes(n)));
    } else out.push({ id: t.id, name: t.name, photo_url: t.photo_url, subjects: [t.subject], with: others });
  }
  return out;
}

// ---- Shared with the teacher's page ----

export function Kpi({ value, label, note, hero, swatch }: { value: number | string; label: string; note?: string; hero?: boolean; swatch?: SatSubject }) {
  return (
    <div className={`sat-kpi${hero ? ' hero' : ''}`}>
      <span className="sat-kpi-label">
        {swatch && <i style={{ background: `var(--sat-${swatch})` }} aria-hidden />}
        {label}
      </span>
      <b>{typeof value === 'number' ? num(value) : value}</b>
      {note && <span className="small muted">{note}</span>}
    </div>
  );
}

export function Scores({ subject, buckets }: { subject: SatSubject; buckets: SatBucket[] }) {
  const n = buckets.reduce((s, b) => s + b.count, 0);
  return (
    <ChartCard
      title={t('{subject} scores', { subject: t(SUBJECT[subject]) })}
      sub={n === 0 ? t('None counted.') : tn(n, '{n} student, by score.', '{n} students, by score.')}
      table={
        <table>
          <thead>
            <tr>
              <th className="num">{t('Score')}</th>
              <th className="num">{t('Students')}</th>
              <th className="num">{t('Points each')}</th>
            </tr>
          </thead>
          <tbody>
            {[...buckets].reverse().map((b) => (
              <tr key={b.score}>
                <td className="num">{b.score}</td>
                <td className="num">{b.count}</td>
                <td className="num">{pts(b.points)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <Columns
        every
        height={180}
        subjects={[subject]}
        label={t('{subject}: students by score', { subject: t(SUBJECT[subject]) })}
        columns={buckets.map((b) => ({ key: String(b.score), tick: [String(b.score)], title: `${t(SUBJECT[subject])} ${b.score}`, values: { [subject]: b.count } }))}
      />
    </ChartCard>
  );
}
