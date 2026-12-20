import { ArrowLeft } from 'lucide-react';
import { Link, useNavigate, useParams } from 'react-router';

import { useSatTeacher, type SatSubject } from '../api/hooks';
import { Empty, ErrorNotice, Loading } from '../components/ui';
import { shortDate } from '../lib/dates';
import { ChartCard, Columns, Legend, StackBar, SUBJECTS } from './charts';
import placeholder from './art/placeholder.jpg';
import { PeriodBar, periodPhrase, plural, sittingName, SUBJECT, SUBJECT_SHORT, usePeriod } from './common';
import { branch, properName } from '../lib/names';
import { Kpi, pts, Scores, sittingColumns } from './StatsPage';

// One teacher's results (spec 37.7): their points and what was counted for
// them in the period, by sitting, score and group, and each student's result
// with the points it earned.

export function SatTeacherPage() {
  const id = Number(useParams().id);
  const [period, setPeriod, search] = usePeriod();
  const q = useSatTeacher(id, period);
  const navigate = useNavigate();
  const back = `/results${search ? `?${search}` : ''}`;
  if (q.isPending) return <Loading />;
  if (q.isError) return <ErrorNotice error={q.error} />;
  const d = q.data;
  const t = d.teacher;
  const subjects = SUBJECTS.filter((s) => t[s] > 0);
  const maxGroup = Math.max(1, ...d.groups.map((g) => g.math + g.english));
  return (
    <div className={`stack${q.isPlaceholderData ? ' sat-refetching' : ''}`}>
      <Link to={back} className="small sat-back">
        <ArrowLeft size={15} aria-hidden /> SAT results
      </Link>
      <div className="sat-teacher-head">
        <img className="sat-portrait" src={t.photo_url ?? placeholder} alt="" />
        <div>
          <h1>{t.name}</h1>
          <p className="muted">
            {t.offices.map(branch).join(', ') || 'No branch named'}
            {!t.employed && <span className="chip plain sat-left">No longer in HolliHop</span>}
          </p>
        </div>
      </div>
      <PeriodBar period={period} onChange={setPeriod} />
      {t.total === 0 ? (
        <div className="card">
          <Empty>Nothing counted for {t.name} {periodPhrase(period)}.</Empty>
        </div>
      ) : (
        <>
          <div className="sat-kpis">
            <Kpi hero value={pts(t.points)} label="Points" note={t.last ? `Latest: ${sittingName(t.last)}` : undefined} />
            {SUBJECTS.map((s) => (
              <Kpi
                key={s}
                value={pts(s === 'math' ? t.math_points : t.english_points)}
                label={`${SUBJECT[s]} points`}
                note={`${plural(t[s], 'top score')}, ${d.thresholds[s]} or more`}
                swatch={s}
              />
            ))}
            <Kpi value={t.best} label="Best score" />
            <Kpi value={t.average.toFixed(1)} label="Average score" />
            <Kpi value={t.perfect} label="Perfect 800s" />
          </div>
          <div className="sat-pair">
            <ChartCard
              title="By sitting"
              sub="Top scores at each SAT date."
              legend={subjects.length > 1 ? <Legend subjects={subjects} /> : undefined}
              table={
                <table>
                  <thead>
                    <tr>
                      <th>Sitting</th>
                      {subjects.map((s) => (
                        <th key={s} className="num">
                          {SUBJECT_SHORT[s]}
                        </th>
                      ))}
                    </tr>
                  </thead>
                  <tbody>
                    {[...d.sittings].reverse().map((s) => (
                      <tr key={s.date}>
                        <td>
                          {sittingName(s.date)} <span className="faint small">{shortDate(s.date)}</span>
                        </td>
                        {subjects.map((x) => (
                          <td key={x} className="num">
                            {s[x]}
                          </td>
                        ))}
                      </tr>
                    ))}
                  </tbody>
                </table>
              }>
              <Columns columns={sittingColumns(d.sittings)} subjects={subjects} label={`${t.name}: top scores at each sitting`} />
            </ChartCard>
            {d.groups.length > 0 && (
              <ChartCard
                title="By group"
                sub="The group that taught each student."
                legend={subjects.length > 1 ? <Legend subjects={subjects} /> : undefined}
                table={
                  <table>
                    <thead>
                      <tr>
                        <th>Group</th>
                        {subjects.map((s) => (
                          <th key={s} className="num">
                            {SUBJECT_SHORT[s]}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {d.groups.map((g) => (
                        <tr key={g.name}>
                          <td>{g.name || 'No group'}</td>
                          {subjects.map((x) => (
                            <td key={x} className="num">
                              {g[x]}
                            </td>
                          ))}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                }>
                <div className="sat-rows">
                  {d.groups.map((g) => (
                    <div key={g.name} className="sat-row">
                      <span className="sat-row-name" title={g.name}>
                        {g.name || 'No group'}
                      </span>
                      <StackBar values={{ math: g.math, english: g.english }} max={maxGroup} title={g.name} />
                    </div>
                  ))}
                </div>
              </ChartCard>
            )}
            {subjects.map((s) => (
              <Scores key={s} subject={s} buckets={d.scores[s]} />
            ))}
          </div>
          <section className="stack" style={{ gap: 10 }}>
            <h2>Students ({plural(d.results.length, 'score')})</h2>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>Student</th>
                    <th>Subject</th>
                    <th className="num">Score</th>
                    <th className="num">Points</th>
                    <th className="num">Total</th>
                    <th>Sitting</th>
                    <th>Group</th>
                    <th>Branch</th>
                    <th>From</th>
                  </tr>
                </thead>
                <tbody>
                  {d.results.map((r) => {
                    const open = () => navigate(`/results/certificates/${r.result_id}`);
                    return (
                      <tr key={`${r.result_id}-${r.subject}`} className="clickable" tabIndex={0} onClick={open} onKeyDown={(k) => (k.key === 'Enter' || k.key === ' ') && open()}>
                        <td>
                          <b>{r.student}</b>
                        </td>
                        <td>
                          <SubjectTag subject={r.subject} />
                        </td>
                        <td className="num">
                          <b>{r.score}</b>
                        </td>
                        <td className="num">
                          {r.no_points ? (
                            <span title={`No points: ${r.no_points}`}>
                              0 <span className="small muted">of {pts(r.of)}</span>
                              <span className="small muted sat-shared">{r.no_points.charAt(0).toUpperCase() + r.no_points.slice(1)}</span>
                            </span>
                          ) : r.shared_with.length > 0 ? (
                            <span title={`Shared with ${r.shared_with.join(' and ')}`}>
                              {pts(r.points)} <span className="small muted">of {pts(r.of)}</span>
                              <span className="small muted sat-shared">with {r.shared_with.map(properName).join(' and ')}</span>
                            </span>
                          ) : (
                            pts(r.points)
                          )}
                        </td>
                        <td className="num">{r.total || <span className="faint">not shown</span>}</td>
                        <td className="nowrap">{sittingName(r.date)}</td>
                        <td className="small">{r.group}</td>
                        <td className="small">{r.office}</td>
                        <td className="small muted">{r.kind === 'pdf' ? 'PDF' : 'Picture'}</td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </section>
        </>
      )}
    </div>
  );
}

export function SubjectTag({ subject }: { subject: SatSubject }) {
  return (
    <span className="sat-subject">
      <i style={{ background: `var(--sat-${subject})` }} aria-hidden />
      {SUBJECT[subject]}
    </span>
  );
}
