import { MessageSquareWarning } from 'lucide-react';
import { useState } from 'react';
import { Link } from 'react-router';

import { useExamAppeals, type ExamAppeal } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { msg, t } from '../i18n';
import { dateTime } from '../lib/dates';
import { useNow } from '../lib/now';
import { sittingName } from './common';
import { ago } from './ToDo';

// Re-checks (spec 35.6): a student asks once, within three days of the
// results, for a paper to be looked at again. The examiners answer on the
// paper itself (its sitting's answer sheet): keeping the result with an
// answer, or correcting the paper with a reason.

type Show = 'open' | 'answered';

const ANSWER: Record<ExamAppeal['status'], { label: string; tone: string }> = {
  open: { label: msg('Waiting'), tone: 'warning' },
  accepted: { label: msg('Corrected'), tone: 'success' },
  rejected: { label: msg('Result kept'), tone: 'plain' },
};

export function RechecksPage() {
  const list = useExamAppeals();
  const now = useNow();
  const [show, setShow] = useState<Show>('open');
  const all = list.data?.appeals ?? [];
  const open = all.filter((a) => a.status === 'open').sort((a, b) => a.created_at.localeCompare(b.created_at));
  const answered = all.filter((a) => a.status !== 'open');
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={MessageSquareWarning} />
            {t('Re-checks')}
          </h1>
          <p className="muted">{t('A student may ask once, within three days of the results, for a paper to be looked at again. Open the paper to keep the result with an answer, or to correct it.')}</p>
        </div>
        <div className="seg" role="tablist" aria-label={t('Show')}>
          {(
            [
              ['open', t('Waiting'), open.length],
              ['answered', t('Answered'), answered.length],
            ] as const
          ).map(([k, label, n]) => (
            <button key={k} type="button" role="tab" aria-selected={show === k} className={show === k ? 'on' : ''} onClick={() => setShow(k)}>
              {label}
              <span className="count">{n}</span>
            </button>
          ))}
        </div>
      </div>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : show === 'open' ? (
        open.length === 0 ? (
          <div className="table-wrap">
            <Empty>{t('No re-check is waiting.')}</Empty>
          </div>
        ) : (
          <div className="recheck-list">
            {open.map((a) => (
              <article key={a.id} className="card recheck">
                <div className="recheck-head">
                  <div>
                    <b>
                      {a.student.last_name} {a.student.first_name}
                    </b>
                    <div className="small muted">
                      {sittingName(a)}, {a.exam.title}, {a.group_name}
                    </div>
                  </div>
                  {a.result && (
                    <div className="recheck-score">
                      <b className="tabular">
                        {t('{n} of {total}', { n: a.result.correct, total: a.result.total })}
                      </b>
                      <span className="small muted tabular">{a.result.percent}%</span>
                    </div>
                  )}
                </div>
                <blockquote className="todo-quote">{a.reason}</blockquote>
                <div className="recheck-foot">
                  <span className="small faint">{t('Asked {ago}, {when}', { ago: ago(a.created_at, now), when: dateTime(a.created_at) })}</span>
                  <Link className="btn small" to={`/exams/sessions/${a.session_id}?seat=${a.seat_id}`}>
                    {t('Open the paper')}
                  </Link>
                </div>
              </article>
            ))}
          </div>
        )
      ) : answered.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No re-check is answered yet.')}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Student')}</th>
                <th>{t('Sitting')}</th>
                <th>{t('Asked')}</th>
                <th>{t('Answer')}</th>
              </tr>
            </thead>
            <tbody>
              {answered.map((a) => (
                <tr key={a.id}>
                  <td>
                    <Link to={`/exams/sessions/${a.session_id}?seat=${a.seat_id}`}>
                      {a.student.last_name} {a.student.first_name}
                    </Link>
                    <div className="small faint">{a.group_name}</div>
                  </td>
                  <td className="small">
                    {sittingName(a)}
                    <div className="faint">{a.exam.title}</div>
                  </td>
                  <td className="small" style={{ maxWidth: 320 }}>
                    {a.reason}
                    <div className="faint">{dateTime(a.created_at)}</div>
                  </td>
                  <td className="small" style={{ maxWidth: 320 }}>
                    <span className={`chip ${ANSWER[a.status].tone}`}>{t(ANSWER[a.status].label)}</span>
                    {a.response && <div style={{ marginTop: 4 }}>{a.response}</div>}
                    <div className="faint">
                      {a.resolved_by ?? ''}
                      {a.resolved_at ? `${a.resolved_by ? ', ' : ''}${dateTime(a.resolved_at)}` : ''}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
