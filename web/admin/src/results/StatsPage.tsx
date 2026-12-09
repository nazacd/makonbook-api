import { BarChart3 } from 'lucide-react';
import { useState } from 'react';
import { Link } from 'react-router';

import { useMe, useSatStats, type SatBucket, type SatOverview, type SatSitting, type SatSubject, type SatTeacherRow } from '../api/hooks';
import { Empty, ErrorNotice, Loading, Notice, PageIcon } from '../components/ui';
import { shortDate } from '../lib/dates';
import { ChartCard, Columns, Legend, Spark, StackBar, type Column } from './charts';
import { Avatar, month, PeriodBar, periodPhrase, plural, sittingName, SUBJECT, usePeriod } from './common';

// The statistics (spec 37.7): the teachers' students' SAT results. Each
// student's best score in a subject counts for the teacher who taught them
// that subject, when it reaches the threshold. For the CEO first: the
// figures, the teachers ranked, then when and where.

const FIRST = 12;

export function SatStatsPage() {
  const [period, setPeriod, search] = usePeriod();
  const stats = useSatStats(period);
  const me = useMe().data;
  const d = stats.data;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={BarChart3} />
            SAT results
          </h1>
          <p className="muted">
            Students’ best SAT scores, each counted for the teacher who taught the subject:{' '}
            {d ? (
              <>
                Math from {d.thresholds.math}, Reading and Writing from {d.thresholds.english}.
              </>
            ) : (
              'Math and Reading and Writing, each from its threshold.'
            )}
          </p>
        </div>
      </div>
      <PeriodBar period={period} onChange={setPeriod} offices={d?.offices ?? []} />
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
          {d!.totals.results === 0 ? (
            <div className="card">
              <Empty>
                No results counted {periodPhrase(period)}
                {period.office ? ' in this branch' : ''}.
                {me?.super && d!.statuses.counted === 0 && ' Once the history is imported and the bot collects new ones, they show here.'}
              </Empty>
            </div>
          ) : (
            <Overview d={d!} search={search} />
          )}
        </div>
      )}
    </div>
  );
}

function Overview({ d, search }: { d: SatOverview; search: string }) {
  return (
    <>
      <div className="sat-kpis">
        <Kpi hero value={d.totals.students} label="Students counted" note={`${plural(d.totals.results, 'sitting')}, best score each`} />
        <Kpi value={d.totals.math} label={`Math ${d.thresholds.math}+`} swatch="math" />
        <Kpi value={d.totals.english} label={`Reading and Writing ${d.thresholds.english}+`} swatch="english" />
        <Kpi value={d.totals.perfect} label="Perfect 800s" />
        <Kpi value={d.totals.teachers} label="Teachers credited" />
      </div>
      <Teachers rows={d.teachers} sittings={d.sittings} search={search} />
      <div className="sat-pair">
        <Sittings sittings={d.sittings} />
        <Branches rows={d.branches} />
      </div>
      <div className="sat-pair">
        <Scores subject="math" buckets={d.scores.math} />
        <Scores subject="english" buckets={d.scores.english} />
      </div>
      <Top rows={d.top} />
    </>
  );
}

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

/** The sittings as columns: the month, and the year under its first sitting. */
export function sittingColumns(sittings: SatSitting[]): Column[] {
  return sittings.map((s, i) => {
    const year = s.date.slice(0, 4);
    const first = sittings[i - 1]?.date.slice(0, 4) !== year;
    return { key: s.date, tick: [month(s.date), first ? year : undefined], title: sittingName(s.date), values: { math: s.math, english: s.english } };
  });
}

function Teachers({ rows, sittings, search }: { rows: SatTeacherRow[]; sittings: SatSitting[]; search: string }) {
  const [all, setAll] = useState(false);
  const shown = all ? rows : rows.slice(0, FIRST);
  const max = Math.max(1, ...rows.map((t) => t.total));
  const dates = sittings.map((s) => sittingName(s.date));
  const href = (id: number) => `/results/teachers/${id}${search ? `?${search}` : ''}`;
  return (
    <ChartCard
      title="Teachers"
      sub="Ranked by students counted. A student taught both subjects by one teacher counts twice."
      legend={<Legend />}
      table={
        <table>
          <thead>
            <tr>
              <th className="num">#</th>
              <th>Teacher</th>
              <th>Branches</th>
              <th className="num">Math</th>
              <th className="num">R&amp;W</th>
              <th className="num">Counted</th>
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
                <td className="small">{t.offices.join(', ')}</td>
                <td className="num">{t.math}</td>
                <td className="num">{t.english}</td>
                <td className="num">
                  <b>{t.total}</b>
                </td>
                <td className="num">{t.best}</td>
                <td className="num">{t.average.toFixed(1)}</td>
                <td className="num">{t.perfect}</td>
                <td className="nowrap">{t.last ? sittingName(t.last) : ''}</td>
              </tr>
            ))}
          </tbody>
        </table>
      }>
      <div className="sat-board" role="list">
        <div className="sat-board-head" aria-hidden>
          <span />
          <span>Teacher</span>
          <span>Students counted</span>
          <span className="num">Best</span>
          <span className="num">800s</span>
          <span>By sitting</span>
        </div>
        {shown.map((t, i) => (
          <Link key={t.id} to={href(t.id)} className="sat-board-row" role="listitem">
            <span className="sat-rank tabular">{i + 1}</span>
            <span className="sat-who">
              <Avatar name={t.name} photo={t.photo_url} />
              <span className="sat-who-text">
                <b>{t.name}</b>
                <span className="small muted">
                  {t.offices.join(', ')}
                  {!t.employed && <span className="chip plain sat-left">Left</span>}
                </span>
              </span>
            </span>
            <StackBar values={{ math: t.math, english: t.english }} max={max} title={t.name} />
            <span className="num tabular">{t.best}</span>
            <span className="num tabular">{t.perfect || <span className="faint">0</span>}</span>
            <Spark values={t.trend} dates={dates} />
          </Link>
        ))}
      </div>
      {rows.length > FIRST && (
        <button type="button" className="btn secondary small sat-more" onClick={() => setAll(!all)}>
          {all ? `Show the first ${FIRST}` : `Show all ${rows.length} teachers`}
        </button>
      )}
    </ChartCard>
  );
}

function Sittings({ sittings }: { sittings: SatSitting[] }) {
  return (
    <ChartCard
      title="By sitting"
      sub="Scores counted at each SAT date."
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
      <Columns columns={sittingColumns(sittings)} label="Scores counted at each sitting, Math and Reading and Writing" />
    </ChartCard>
  );
}

function Branches({ rows }: { rows: SatOverview['branches'] }) {
  const max = Math.max(1, ...rows.map((b) => b.math + b.english));
  return (
    <ChartCard
      title="By branch"
      sub="Where the students studied: the branch of the group that taught them."
      legend={<Legend />}
      table={
        <table>
          <thead>
            <tr>
              <th>Branch</th>
              <th className="num">Math</th>
              <th className="num">R&amp;W</th>
              <th className="num">Together</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((b) => (
              <tr key={b.id}>
                <td>{b.name}</td>
                <td className="num">{b.math}</td>
                <td className="num">{b.english}</td>
                <td className="num">{b.math + b.english}</td>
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
            <div key={b.id} className="sat-row">
              <span className="sat-row-name">{b.name}</span>
              <StackBar values={{ math: b.math, english: b.english }} max={max} title={b.name} />
            </div>
          ))}
        </div>
      )}
    </ChartCard>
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
            </tr>
          </thead>
          <tbody>
            {[...buckets].reverse().map((b) => (
              <tr key={b.score}>
                <td className="num">{b.score}</td>
                <td className="num">{b.count}</td>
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

function Top({ rows }: { rows: SatOverview['top'] }) {
  if (rows.length === 0) return null;
  return (
    <section className="stack" style={{ gap: 10 }}>
      <h2>The best results</h2>
      <div className="table-wrap">
        <table>
          <thead>
            <tr>
              <th className="num">#</th>
              <th>Student</th>
              <th>Sitting</th>
              <th className="num">Total</th>
              <th className="num">R&amp;W</th>
              <th className="num">Math</th>
              <th>Credited to</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((r, i) => (
              <tr key={r.result_id}>
                <td className="num">{i + 1}</td>
                <td>
                  <Link to={`/results/certificates/${r.result_id}`}>{r.student}</Link>
                </td>
                <td className="nowrap">{sittingName(r.date)}</td>
                <td className="num">
                  <b>{r.total}</b>
                </td>
                <td className="num">{r.reading_writing}</td>
                <td className="num">{r.math}</td>
                <td className="small">{r.teachers.join(', ')}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  );
}
