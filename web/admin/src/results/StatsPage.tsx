import { Star } from 'lucide-react';
import { useId, useMemo, useState } from 'react';
import { Link } from 'react-router';

import { useMe, useSatStats, type SatBucket, type SatOverview, type SatPeriod, type SatPointsTable, type SatSitting, type SatSubject, type SatTeacherRow } from '../api/hooks';
import { isEverywhere, placeName } from '../components/PlaceFilter';
import { Empty, ErrorNotice, Loading, Notice } from '../components/ui';
import { schoolToday, shortDate } from '../lib/dates';
import { branch, properName } from '../lib/names';
import laurel from './art/laurel.webp';
import placeholder from './art/placeholder.jpg';
import stage from './art/stage.webp';
import { ChartCard, Columns, fill, Legend, StackBar, useTip, type Column } from './charts';
import { comparePhrase, dayMonth, month, PeriodBar, periodPhrase, periodTitle, plural, sittingName, SUBJECT, SUBJECT_SHORT, thisYear, usePeriod } from './common';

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
              {plural(d!.review, 'certificate')} {d!.review === 1 ? 'waits' : 'wait'} for a person before {d!.review === 1 ? 'it counts' : 'they count'}.{' '}
              <Link to="/results/certificates?status=review">Check {d!.review === 1 ? 'it' : 'them'}</Link>
            </Notice>
          )}
          {d!.bands.students === 0 && d!.totals.results === 0 ? (
            <div className="card">
              <Empty>
                No results {periodPhrase(period)}
                {isEverywhere(d!.place) ? '' : ` for ${placeName(d!.place, d!.places)}`}.
                {me?.rights.includes('results_settings') && d!.statuses.counted === 0 && ' Once the history is imported and the bot collects new ones, they show here.'}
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

// ---- The header: the period, its four figures and last year's ----

function Hero({ period, d, onChange }: { period: SatPeriod; d: SatOverview | undefined; onChange: (next: Partial<SatPeriod>) => void }) {
  const where = d ? placeName(d.place, d.places) : '';
  const title = periodTitle(period);
  return (
    <section className="sat-hero" style={{ backgroundImage: `url(${laurel})` }}>
      <div className="sat-hero-text">
        <p className="sat-eyebrow">SATMAKON students’ SAT results{where ? `, ${where}` : ''}</p>
        <h1>{title === 'All time' ? 'All time' : /^\d{4}$/.test(title) && period.to === thisYear().to ? `${title} so far` : title}</h1>
        <p className="sat-hero-sub">{heroSub(period, d)}</p>
      </div>
      <PeriodBar dark period={period} onChange={onChange} places={d?.places} shown={d?.place} years={d?.years.map((y) => y.year) ?? []} />
      {d && (d.bands.students > 0 || d.totals.results > 0) && <Headline d={d} />}
    </section>
  );
}

function heroSub(p: SatPeriod, d: SatOverview | undefined): string {
  const c = d?.compare;
  const vs = c ? `, compared with ${comparePhrase(c)}` : '';
  if (!p.from && !p.to) {
    const first = d?.years[0]?.year;
    return first ? `Every result since ${first}.` : 'Every result.';
  }
  const y = p.from.slice(0, 4);
  if (p.from === `${y}-01-01` && p.to === `${y}-12-31`) return `The whole year${vs}.`;
  if (p.from === `${y}-01-01` && p.to === schoolToday()) return `1 January to ${dayMonth(p.to)}${vs}.`;
  return `${periodPhrase(p).replace(/^\w/, (x) => x.toUpperCase())}${vs}.`;
}

function Headline({ d }: { d: SatOverview }) {
  const c = d.compare;
  const of = c ? comparePhrase(c) : '';
  return (
    <div className="sat-headline">
      <Figure value={d.bands.students} label="students got their SAT scores" before={c?.bands.students} of={of} />
      <Figure value={d.bands.total[0]?.count ?? 0} label="scored 1500 or more" before={c?.bands.total[0]?.count} of={of} />
      <Figure value={d.bands.average} label="average total score" before={c?.bands.average} of={of} />
      <Figure value={d.totals.perfect} label="perfect 800s" before={c?.totals.perfect} of={of} />
    </div>
  );
}

function Figure({ value, label, before, of }: { value: number; label: string; before?: number; of: string }) {
  return (
    <div className="sat-figure">
      <b className="tabular">{value.toLocaleString('en-GB')}</b>
      <span className="sat-figure-label">{label}</span>
      {before !== undefined && (
        <span className="sat-figure-then">
          <Change now={value} before={before} of={of} />
          <span>
            {before.toLocaleString('en-GB')} in {of}
          </span>
        </span>
      )}
    </div>
  );
}

/** Up, down or the same against the comparison, as an arrow, a figure and words for screen readers. */
export function Change({ now, before, of }: { now: number; before: number | null | undefined; of: string }) {
  if (before === null || before === undefined) return null;
  const diff = Math.round((now - before) * 100) / 100;
  const way = diff > 0 ? 'up' : diff < 0 ? 'down' : 'same';
  const words = diff === 0 ? `the same as in ${of} (${pts(before)})` : `${way} ${pts(Math.abs(diff))} from ${pts(before)} in ${of}`;
  return (
    <span className={`sat-change ${way}`} title={words}>
      <span aria-hidden>
        {diff > 0 ? '▲' : diff < 0 ? '▼' : '='} {diff === 0 ? 'same' : pts(Math.abs(diff))}
      </span>
      <span className="visually-hidden">{words}</span>
    </span>
  );
}

// ---- The page ----

function Overview({ d, search, period }: { d: SatOverview; search: string; period: SatPeriod }) {
  const of = d.compare ? comparePhrase(d.compare) : '';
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
          <h2>Every top score</h2>
          <p className="small muted">
            The scores that earn points: Math from {d.thresholds.math}, Reading and Writing from {d.thresholds.english}.
          </p>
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


/** Points as people write them: "6", "2.5", "12.75". */
export const pts = (n: number) => n.toLocaleString('en-GB', { maximumFractionDigits: 2 });

const split = (t: { math: number; english: number }) =>
  [t.math > 0 && `${t.math} Math`, t.english > 0 && `${t.english} ${SUBJECT_SHORT.english}`].filter(Boolean).join(', ');

// ---- The rating: overall, and Math's and Reading and Writing's apart ----

type Board = 'all' | SatSubject;
const BOARD: Record<Board, string> = { all: 'Overall', math: 'Math', english: 'Reading and Writing' };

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
        <h2 id="sat-podium">The top teachers</h2>
        <p>
          {board === 'all'
            ? 'Ranked by points: each student’s best score in a subject earns its teacher the points of the table below, a higher score more.'
            : `Ranked by their students’ ${BOARD[board]} points alone.`}
        </p>
      </div>
      <div className="toolbar sat-filters on-dark sat-boards">
        <div className="seg" role="group" aria-label="Rating">
          {(['all', 'math', 'english'] as const).map((b) => (
            <button key={b} type="button" className={board === b ? 'on' : ''} aria-pressed={board === b} onClick={() => onBoard(b)}>
              {BOARD[b]}
            </button>
          ))}
        </div>
      </div>
      {rows.length === 0 ? (
        <p className="sat-stage-none">No {BOARD[board]} points yet in this period.</p>
      ) : (
        <ol className={`sat-podium n${rows.length}`}>
          {order.map((i) => {
            const t = rows[i]!;
            const n = scoresOf(t, board);
            return (
              <li key={t.id} className={`sat-place p${i + 1}`}>
                <Link to={href(t.id)} className="sat-place-card">
                  <span className="sat-place-frame">
                    <Portrait t={t} />
                    <span className="sat-medal" aria-label={`Place ${i + 1}`}>
                      {i + 1}
                    </span>
                  </span>
                  <b className="sat-place-name">{t.name}</b>
                  <span className="sat-place-count">
                    <b className="tabular">{pts(pointsOf(t, board))}</b> {pointsOf(t, board) === 1 ? 'point' : 'points'}
                  </span>
                  <span className="sat-place-split">{board === 'all' ? split(t) : plural(n, 'top score')}</span>
                  {beforeOf(t, board) !== null && <Change now={pointsOf(t, board)} before={beforeOf(t, board)} of={of} />}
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
      title={board === 'all' ? 'Everyone else on the board' : `Everyone else in ${BOARD[board]}`}
      sub={`${board === 'all' ? 'Points' : `${BOARD[board]} points`} of each teacher’s students, the bar by subject. A student taught both subjects by one teacher earns them both. The table has every teacher.`}
      legend={<Legend subjects={subjects} />}
      table={
        <table>
          <thead>
            <tr>
              <th className="num">#</th>
              <th>Teacher</th>
              <th>Branches</th>
              <th className="num">Points</th>
              {board === 'all' && <th className="num">Math points</th>}
              {board === 'all' && <th className="num">R&amp;W points</th>}
              {compares && <th className="num">Before</th>}
              {board !== 'english' && <th className="num">Math top scores</th>}
              {board !== 'math' && <th className="num">R&amp;W top scores</th>}
              <th className="num">Best</th>
              <th className="num">Average</th>
              <th className="num">800s</th>
              <th>Latest</th>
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
                <td className="num">{t.average.toFixed(1)}</td>
                <td className="num">{t.perfect}</td>
                <td className="nowrap">{t.last ? sittingName(t.last) : ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <ol className="sat-ranks">
        {shown.map((t, k) => (
          <li key={t.id}>
            <Link to={href(t.id)} className="sat-rank-row">
              <span className="sat-rank tabular">{k + 4}</span>
              <Portrait t={t} />
              <span className="sat-who-text">
                <b>{t.name}</b>
                <span className="small muted">
                  {t.offices.map(branch).join(', ')}
                  {!t.employed && <span className="chip plain sat-left">Left</span>}
                </span>
              </span>
              <StackBar
                values={board === 'all' ? { math: t.math_points, english: t.english_points } : { [board]: pointsOf(t, board) }}
                max={max}
                title={`${t.name}, points`}
                shown={pts(pointsOf(t, board))}
              />
              <span className="sat-rank-change">{beforeOf(t, board) !== null && <Change now={pointsOf(t, board)} before={beforeOf(t, board)} of={of} />}</span>
            </Link>
          </li>
        ))}
      </ol>
      {rest.length > LIST && (
        <button type="button" className="btn secondary small sat-more" onClick={() => setAll(!all)}>
          {all ? 'Show fewer' : `Show all ${rows.length} teachers`}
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
        {SUBJECT[subject]}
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
        <h2 id="sat-how">How the rating works</h2>
        <p className="small muted">
          Each student’s best score in a subject in the period earns the points below for the teacher who taught it, and for the place where they studied. A score between
          two rows earns the lower row’s points; below the first row, none. The Math and Reading and Writing ratings count that subject alone.
          {noTeacher > 0 &&
            ` ${plural(noTeacher, 'subject')} counted with no teacher (Online students no teacher’s account sent) ${noTeacher === 1 ? 'counts' : 'count'} for the place only.`}{' '}
          The points are set in Results settings.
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
const WHICH: Record<Which, string> = { total: 'Total', math: 'Math', english: 'Reading and Writing' };
const bandColor = (w: Which) => (w === 'total' ? 'var(--sat-total)' : fill(w));

function bandName(b: { from: number; to: number }, w: Which): string {
  if (b.from === b.to) return String(b.from);
  if (b.from === (w === 'total' ? 400 : 200)) return `Below ${b.to + 10}`;
  return `${b.from}–${b.to}`;
}

function BandsCard({ d, period }: { d: SatOverview; period: SatPeriod }) {
  const [which, setWhich] = useState<Which>('total');
  const tip = useTip();
  const rows = d.bands[which];
  const before = d.compare?.bands[which];
  const of = d.compare ? comparePhrase(d.compare) : '';
  const n = rows.reduce((s, b) => s + b.count, 0);
  const max = Math.max(1, ...rows.map((b) => b.count), ...(before ?? []).map((b) => b.count));
  const now = periodTitle(period);
  const nowLabel = /^\d{4}$/.test(now) && period.to === thisYear().to ? `${now} so far` : now;
  const sub =
    which === 'total'
      ? `Every student with a result of ours, by their best total out of 1600.`
      : `Every student taught ${WHICH[which]} by us, by their best ${WHICH[which]} score out of 800.`;
  return (
    <ChartCard
      title="How high our students scored"
      sub={sub}
      legend={
        <div className="sat-legend">
          <span>
            <i style={{ background: bandColor(which) }} aria-hidden />
            {nowLabel}
          </span>
          {before && (
            <span>
              <i className="sat-ghost-swatch" aria-hidden />
              {of.replace(/^the s/, 'S')}
            </span>
          )}
        </div>
      }
      table={
        <table>
          <thead>
            <tr>
              <th>{WHICH[which]}</th>
              <th className="num">Students</th>
              <th className="num">Share</th>
              {before && <th className="num">{of.replace(/^the s/, 'S')}</th>}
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
      <div className="seg sat-which" role="group" aria-label="Which score">
        {(['total', 'math', 'english'] as const).map((w) => (
          <button key={w} type="button" className={which === w ? 'on' : ''} aria-pressed={which === w} onClick={() => setWhich(w)}>
            {WHICH[w]}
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
              ...(prev !== undefined ? [{ key: 'then', value: String(prev), label: of, color: 'var(--text-3)' }] : []),
            ];
            const show = (el: Element, x: number, y: number) => tip.at(el, x, y, `${WHICH[which]} ${bandName(b, which)}`, lines);
            return (
              <li
                key={b.from}
                className="sat-band"
                tabIndex={0}
                aria-label={`${bandName(b, which)}: ${plural(b.count, 'student')}, ${share}%${prev !== undefined ? `; ${prev} in ${of}` : ''}`}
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
        <h2 id="sat-years">Year by year</h2>
        <p className="small muted">Each calendar year, every student with a result of ours; in colour, those who scored 1500 or more.</p>
      </div>
      <div className="sat-years">
        {[...years].reverse().map((y) => (
          <div key={y.year} className="sat-year">
            <span className="sat-year-name">
              {y.year}
              {y.year === current && <span className="small muted"> so far</span>}
            </span>
            <b className="tabular">{y.students.toLocaleString('en-GB')}</b>
            <span className="small muted">students</span>
            <span className="sat-year-bar" role="img" aria-label={`${y.students} students, ${y.top} of them 1500 or more`}>
              <span style={{ width: `${(y.students / max) * 100}%` }}>
                <span style={{ width: `${y.students ? (y.top / y.students) * 100 : 0}%` }} />
              </span>
            </span>
            <dl className="sat-year-facts">
              <div>
                <dt>1500 or more</dt>
                <dd className="tabular">{y.top}</dd>
              </div>
              <div>
                <dt>Average total</dt>
                <dd className="tabular">{y.average.toLocaleString('en-GB')}</dd>
              </div>
              <div>
                <dt>Perfect 800s</dt>
                <dd className="tabular">{y.perfect}</dd>
              </div>
              <div>
                <dt>Top scores</dt>
                <dd className="tabular">{y.math + y.english}</dd>
              </div>
              <div>
                <dt>Points</dt>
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
const rowName = (b: PlaceRow) => (b.department === 'online' ? 'Online' : branch(b.name));

function Branches({ rows, of, everywhere }: { rows: SatOverview['branches']; of: string; everywhere: boolean }) {
  const max = Math.max(1, ...rows.map((b) => b.points));
  const compares = rows[0]?.before_points !== null && rows.length > 0;
  const noTeacher = rows.some((b) => b.no_teacher > 0);
  return (
    <ChartCard
      title={everywhere ? 'By place' : 'By branch'}
      sub="Points by where the students studied, the bar by top scores in each subject. Online is the Online department."
      legend={<Legend />}
      table={
        <table>
          <thead>
            <tr>
              <th>Place</th>
              <th>Region</th>
              <th className="num">Points</th>
              {compares && <th className="num">Before</th>}
              <th className="num">Math</th>
              <th className="num">R&amp;W</th>
              {noTeacher && <th className="num">No teacher</th>}
            </tr>
          </thead>
          <tbody>
            {rows.map((b) => (
              <tr key={b.id}>
                <td>{rowName(b)}</td>
                <td>{b.department === 'online' ? '' : b.region || 'Not placed yet'}</td>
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
        <Empty>No branch named yet.</Empty>
      ) : (
        <div className="sat-rows">
          {rows.map((b) => (
            <div key={b.id} className="sat-row with-change">
              <span className="sat-row-name">
                {rowName(b)}
                {b.department === 'offline' && <small className="sat-row-where">{b.region || 'No region yet'}</small>}
              </span>
              <span className="sat-place-bar" style={{ width: `${Math.max(2, (b.points / max) * 100)}%` }}>
                <StackBar values={{ math: b.math, english: b.english }} max={b.math + b.english} title={`${rowName(b)}, top scores`} shown={`${pts(b.points)} pts`} />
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
    return { key: s.date, tick: [month(s.date), first ? year : undefined], title: sittingName(s.date), values: { math: s.math, english: s.english } };
  });
}

function Sittings({ sittings }: { sittings: SatSitting[] }) {
  return (
    <ChartCard
      title="By SAT date"
      sub="Top scores at each sitting."
      legend={<Legend />}
      table={
        <table>
          <thead>
            <tr>
              <th>Sitting</th>
              <th className="num">Math</th>
              <th className="num">R&amp;W</th>
              <th className="num">Together</th>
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
      <Columns columns={sittingColumns(sittings)} label="Top scores at each sitting, Math and Reading and Writing" />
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
        <p className="sat-eyebrow">Honour board</p>
        <h2 id="sat-best">The best results</h2>
        <p>The highest totals among the top scores, and who taught them.</p>
      </header>
      <ol className="sat-board-first" aria-label="First place">
        {first.map((r) => (
          <li key={r.result_id}>
            <Champion r={r} />
          </li>
        ))}
      </ol>
      {rest.length > 0 && (
        <ol className={`sat-board-list${rest.length > 5 ? ' two' : ''}`} aria-label="The next places">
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
  const side = (t: Teacher | undefined, at: 'left' | 'right') =>
    t && (
      <span className={`sat-champion-teacher ${at}`}>
        <img src={t.photo_url ?? placeholder} alt="" loading="lazy" decoding="async" />
        <b>{properName(t.name)}</b>
        <small>
          Taught {t.subjects}
          {t.with.length > 0 && ` with ${t.with.map(properName).join(' and ')}`}
        </small>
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
    <span className={`sat-arch-part${score === 800 ? ' perfect' : ''}`} title={score === 800 ? 'A perfect 800' : undefined}>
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
        {part('Reading and Writing', r.reading_writing)}
        <i aria-hidden="true" />
        {part('Math', r.math)}
      </span>
      <b>Section scores</b>
      <small>Out of 800 each</small>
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
      <span className="sat-honour-place" aria-label={`Place ${place}`}>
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
            {teachers.map((t) => (
              <img key={t.id} src={t.photo_url ?? placeholder} alt="" loading="lazy" decoding="async" />
            ))}
          </span>
          <span className="sat-honour-names">
            {teachers.map((t) => (
              <span key={t.id}>
                {properName(t.name)} <small>{t.subjects}</small>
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
    <span className={score === 800 ? 'perfect' : undefined} title={score === 800 ? 'A perfect 800' : undefined}>
      {score === 800 && <Star aria-hidden="true" />}
      {label} {score}
    </span>
  );
  return (
    <span className="sat-board-sections">
      {part('R&W', r.reading_writing)}
      {part('Math', r.math)}
      <span>{sittingName(r.date)}</span>
    </span>
  );
}

type Teacher = { id: number; name: string; photo_url: string | null; subjects: string; with: string[] };

/**
 * A result's teachers, each once with the subjects they taught. A subject
 * split between teachers (spec 37.8) has them all, or with lead only the
 * one with the biggest share, the others named as `with`: the champion's
 * wreath has a side for each subject.
 */
function byTeacher(r: Top, lead = false): Teacher[] {
  const out: { id: number; name: string; photo_url: string | null; subjects: SatSubject[]; with: string[] }[] = [];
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
  return out.map((t) => ({ ...t, subjects: t.subjects.length === 2 ? 'R&W and Math' : SUBJECT_SHORT[t.subjects[0] ?? 'math'] }));
}

// ---- Shared with the teacher's page ----

export function Kpi({ value, label, note, hero, swatch }: { value: number | string; label: string; note?: string; hero?: boolean; swatch?: SatSubject }) {
  return (
    <div className={`sat-kpi${hero ? ' hero' : ''}`}>
      <span className="sat-kpi-label">
        {swatch && <i style={{ background: `var(--sat-${swatch})` }} aria-hidden />}
        {label}
      </span>
      <b>{typeof value === 'number' ? value.toLocaleString('en-GB') : value}</b>
      {note && <span className="small muted">{note}</span>}
    </div>
  );
}

export function Scores({ subject, buckets }: { subject: SatSubject; buckets: SatBucket[] }) {
  const n = buckets.reduce((s, b) => s + b.count, 0);
  return (
    <ChartCard
      title={`${SUBJECT[subject]} scores`}
      sub={n === 0 ? 'None counted.' : `${plural(n, 'student')}, by score.`}
      table={
        <table>
          <thead>
            <tr>
              <th className="num">Score</th>
              <th className="num">Students</th>
              <th className="num">Points each</th>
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
        label={`${SUBJECT[subject]}: students by score`}
        columns={buckets.map((b) => ({ key: String(b.score), tick: [String(b.score)], title: `${SUBJECT[subject]} ${b.score}`, values: { [subject]: b.count } }))}
      />
    </ChartCard>
  );
}
