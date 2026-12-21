import { ClipboardCheck } from 'lucide-react';
import { useState } from 'react';
import { Link } from 'react-router';

import { useExams, type Exam, type ExamSession } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dateTime, schoolToday } from '../lib/dates';
import { useNow } from '../lib/now';
import { KIND, SittingChip, stageOf, SUBJECT, years, type Stage } from './common';
import { Progress } from './ToDo';

// Mid-term and final exams (spec 35, D59): set here for groups, sat on
// paper, typed and checked here by the examiners, published into the term
// grades. A card per exam; each of its sittings with where it stands.

const STEPS = [msg('Set'), msg('Sat'), msg('Checked'), msg('Published')] as const;
const STEP_OF: Record<Stage, number> = { coming: 0, sitting: 1, typing: 2, ready: 3, published: 4 };

/** The sitting's way from set to published: the steps done, the one it is at. */
export function Track({ stage }: { stage: Stage }) {
  const at = STEP_OF[stage];
  return (
    <ol className="track" aria-label={t('Where it stands')}>
      {STEPS.map((label, i) => (
        <li key={label} className={i < at ? 'done' : i === at ? 'now' : ''} aria-current={i === at ? 'step' : undefined}>
          <span className="track-dot" aria-hidden />
          <span className="track-label">{t(label)}</span>
        </li>
      ))}
    </ol>
  );
}

export function ExamsPage() {
  const list = useExams();
  const now = useNow();
  const rows = list.data?.exams ?? [];
  const current = years(schoolToday(new Date(now)))[1]!;
  const known = [...new Set([current, ...rows.map((e) => e.academic_year)])].sort().reverse();
  const [year, setYear] = useState<string>('');
  const shown = year ? rows.filter((e) => e.academic_year === year) : rows;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={ClipboardCheck} />
            {t('Exams')}
          </h1>
          <p className="muted">{t('Monthly, mid-term and final exams on paper. You type the papers in once a sitting is over; publishing gives the students their results, which count in their course grades.')}</p>
        </div>
        <Link className="btn" to="/exams/new">
          {t('New exam')}
        </Link>
      </div>
      {rows.length > 0 && known.length > 1 && (
        <div className="seg" role="tablist" aria-label={t('Academic year')} style={{ justifySelf: 'start' }}>
          {['', ...known].map((y) => (
            <button key={y || 'all'} type="button" role="tab" aria-selected={year === y} className={year === y ? 'on' : ''} onClick={() => setYear(y)}>
              {y || t('All years')}
            </button>
          ))}
        </div>
      )}
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : shown.length === 0 ? (
        <div className="table-wrap">
          <Empty>{rows.length === 0 ? t('No exams yet. Set the first one: choose its groups, then add a sitting for each subject.') : t('No exams that year.')}</Empty>
        </div>
      ) : (
        <div className="exam-cards">
          {shown.map((e) => (
            <ExamCard key={e.id} e={e} now={now} />
          ))}
        </div>
      )}
    </div>
  );
}

function ExamCard({ e, now }: { e: Exam; now: number }) {
  const subjects = (['english', 'math'] as const).filter((s) => e.groups.some((g) => g.subject === s));
  const appeals = e.sessions.reduce((n, s) => n + s.counts.appeals, 0);
  return (
    <article className="card exam-card">
      <div className="exam-card-head">
        <div>
          <Link to={`/exams/${e.id}`} className="exam-card-title">
            {e.title}
          </Link>
          <div className="small muted">
            {t(KIND[e.kind])}, {e.academic_year}. {tn(e.groups.length, '{n} group', '{n} groups')}.
          </div>
        </div>
        <div className="toolbar">
          {appeals > 0 && <span className="chip warning">{tn(appeals, '{n} re-check', '{n} re-checks')}</span>}
          <Link className="btn secondary small" to={`/exams/${e.id}`}>
            {t('Open|action')}
          </Link>
        </div>
      </div>
      {subjects.length === 0 ? (
        <p className="small muted" style={{ margin: 0 }}>{t('No groups yet.')}</p>
      ) : (
        subjects.map((sub) => {
          const sittings = e.sessions.filter((s) => s.subject === sub);
          return (
            <div key={sub} className="exam-subject">
              <div className="exam-subject-head">
                <b>{t(SUBJECT[sub])}</b>
                <span className="small muted">
                  {e.groups
                    .filter((g) => g.subject === sub)
                    .map((g) => g.name)
                    .join(', ')}
                </span>
              </div>
              {sittings.length === 0 ? (
                <div className="exam-sitting none">
                  <span className="small muted">{t('No sitting yet.')}</span>
                  {e.editable && (
                    <Link className="btn secondary small" to={`/exams/${e.id}?add=${sub}`}>
                      {t('Add the {subject} sitting', { subject: t(SUBJECT[sub]) })}
                    </Link>
                  )}
                </div>
              ) : (
                sittings.map((s) => <SittingRow key={s.id} s={s} now={now} />)
              )}
            </div>
          );
        })
      )}
    </article>
  );
}

function SittingRow({ s, now }: { s: ExamSession; now: number }) {
  const stage = stageOf(s, now);
  return (
    <Link to={`/exams/sessions/${s.id}`} className="exam-sitting">
      <span className="exam-sitting-name">
        <b>{s.retake ? t('Retake') : t('Main sitting')}</b>
        <span className="small muted">
          {dateTime(s.starts_at)}
          {s.room ? `, ${s.room}` : ''}
        </span>
      </span>
      <Track stage={stage} />
      <span className="exam-sitting-state">{stage === 'typing' ? <Progress s={s} /> : <SittingChip s={s} now={now} />}</span>
    </Link>
  );
}
