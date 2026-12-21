import { ArrowLeft } from 'lucide-react';
import { Link, useNavigate, useParams } from 'react-router';

import { useSatTeacher, type SatSubject } from '../api/hooks';
import { Empty, ErrorNotice, Loading } from '../components/ui';
import { andList, t, tn } from '../i18n';
import { monthYear, shortDate } from '../lib/dates';
import { ChartCard, Columns, Legend, StackBar, SUBJECTS } from './charts';
import placeholder from './art/placeholder.jpg';
import { PeriodBar, periodPhrase, sittingName, SUBJECT, SUBJECT_SHORT, usePeriod } from './common';
import { branch, properName } from '../lib/names';
import { Kpi, oneDecimal, pts, Scores, sittingColumns } from './StatsPage';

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
  const who = d.teacher;
  const subjects = SUBJECTS.filter((s) => who[s] > 0);
  const maxGroup = Math.max(1, ...d.groups.map((g) => g.math + g.english));
  const when = periodPhrase(period);
  return (
    <div className={`stack${q.isPlaceholderData ? ' sat-refetching' : ''}`}>
      <Link to={back} className="small sat-back">
        <ArrowLeft size={15} aria-hidden /> {t('SAT results')}
      </Link>
      <div className="sat-teacher-head">
        <img className="sat-portrait" src={who.photo_url ?? placeholder} alt="" />
        <div>
          <h1>{who.name}</h1>
          <p className="muted">
            {who.offices.map(branch).join(', ') || t('No branch named')}
            {!who.employed && <span className="chip plain sat-left">{t('No longer in HolliHop')}</span>}
          </p>
        </div>
      </div>
      <PeriodBar period={period} onChange={setPeriod} />
      {who.total === 0 ? (
        <div className="card">
          <Empty>{when === null ? t('Nothing counted for {name} yet.', { name: who.name }) : t('Nothing counted for {name} {period}.', { name: who.name, period: when })}</Empty>
        </div>
      ) : (
        <>
          <div className="sat-kpis">
            <Kpi hero value={pts(who.points)} label={t('Points|teacher')} note={who.last ? t('Latest: {sitting}', { sitting: monthYear(who.last) }) : undefined} />
            {SUBJECTS.map((s) => (
              <Kpi
                key={s}
                value={pts(s === 'math' ? who.math_points : who.english_points)}
                label={s === 'math' ? t('Math points') : t('Reading and Writing points')}
                note={tn(who[s], '{n} top score, {min} or more', '{n} top scores, {min} or more', { min: d.thresholds[s] })}
                swatch={s}
              />
            ))}
            <Kpi value={who.best} label={t('Best score')} />
            <Kpi value={oneDecimal(who.average)} label={t('Average score')} />
            <Kpi value={who.perfect} label={t('Perfect 800s')} />
          </div>
          <div className="sat-pair">
            <ChartCard
              title={t('By sitting')}
              sub={t('Top scores at each SAT date.')}
              legend={subjects.length > 1 ? <Legend subjects={subjects} /> : undefined}
              table={
                <table>
                  <thead>
                    <tr>
                      <th>{t('Sitting')}</th>
                      {subjects.map((s) => (
                        <th key={s} className="num">
                          {t(SUBJECT_SHORT[s])}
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
              <Columns columns={sittingColumns(d.sittings)} subjects={subjects} label={t('{name}: top scores at each sitting', { name: who.name })} />
            </ChartCard>
            {d.groups.length > 0 && (
              <ChartCard
                title={t('By group')}
                sub={t('The group that taught each student.')}
                legend={subjects.length > 1 ? <Legend subjects={subjects} /> : undefined}
                table={
                  <table>
                    <thead>
                      <tr>
                        <th>{t('Group')}</th>
                        {subjects.map((s) => (
                          <th key={s} className="num">
                            {t(SUBJECT_SHORT[s])}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody>
                      {d.groups.map((g) => (
                        <tr key={g.name}>
                          <td>{g.name || t('No group')}</td>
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
                        {g.name || t('No group')}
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
            <h2>{tn(d.results.length, 'Students ({n} score)', 'Students ({n} scores)')}</h2>
            <div className="table-wrap">
              <table>
                <thead>
                  <tr>
                    <th>{t('Student')}</th>
                    <th>{t('Subject')}</th>
                    <th className="num">{t('Score')}</th>
                    <th className="num">{t('Points|teacher')}</th>
                    <th className="num">{t('Total|score')}</th>
                    <th>{t('Sitting')}</th>
                    <th>{t('Group')}</th>
                    <th>{t('Branch')}</th>
                    <th>{t('From|source')}</th>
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
                            <span title={t('No points: {why}', { why: r.no_points })}>
                              0 <span className="small muted">{t('of {n}', { n: pts(r.of) })}</span>
                              <span className="small muted sat-shared">{r.no_points.charAt(0).toUpperCase() + r.no_points.slice(1)}</span>
                            </span>
                          ) : r.shared_with.length > 0 ? (
                            <span title={t('Shared with {names}', { names: andList(r.shared_with) })}>
                              {pts(r.points)} <span className="small muted">{t('of {n}', { n: pts(r.of) })}</span>
                              <span className="small muted sat-shared">{t('with {names}', { names: andList(r.shared_with.map(properName)) })}</span>
                            </span>
                          ) : (
                            pts(r.points)
                          )}
                        </td>
                        <td className="num">{r.total || <span className="faint">{t('not shown')}</span>}</td>
                        <td className="nowrap">{sittingName(r.date)}</td>
                        <td className="small">{r.group}</td>
                        <td className="small">{r.office}</td>
                        <td className="small muted">{r.kind === 'pdf' ? 'PDF' : t('Picture')}</td>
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
      {t(SUBJECT[subject])}
    </span>
  );
}
