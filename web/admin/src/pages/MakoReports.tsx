import { Bot } from 'lucide-react';
import { useState } from 'react';
import { Link } from 'react-router';

import { useMakoReports, useMe, useSetMakoReportStatus, type MakoReport } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { msg, t } from '../i18n';
import { dateTime } from '../lib/dates';
import { RichText } from '../practice/RichText';

// Mako's answers students reported (spec 44.5), beside their reports on
// questions: the question, what the student asked and the answer, as they
// were. The rest of the conversation stays the student's.

const REASON: Record<string, string> = { wrong: msg('Wrong answer'), unclear: msg('Hard to understand'), offensive: msg('Offensive'), other: msg('Something else') };

const KIND: Record<string, string> = {
  message: msg('An answer in a conversation'),
  explanation: msg('An explanation of a homework mistake'),
  hint: msg('A hint'),
  remix: msg('A new question Mako made'),
};

type Status = 'open' | 'resolved';

export function MakoReportsPage() {
  const [status, setStatus] = useState<Status>('open');
  const open = useMakoReports('open');
  const resolved = useMakoReports('resolved');
  const list = status === 'open' ? open : resolved;
  const editor = useMe().data?.rights.includes('practice') ?? false;
  const set = useSetMakoReportStatus();

  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Bot} />
            {t('Mako’s answers')}
          </h1>
          <p className="muted">{t('Answers of Mako that students reported in the app. Look at each one, then resolve the report.')}</p>
        </div>
        <div className="seg" role="tablist" aria-label={t('Which reports')}>
          {(['open', 'resolved'] as const).map((s) => {
            const n = (s === 'open' ? open : resolved).data?.length;
            return (
              <button key={s} role="tab" aria-selected={status === s} className={status === s ? 'on' : ''} onClick={() => setStatus(s)}>
                {s === 'open' ? t('Open|state') : t('Resolved')}
                {n != null && (
                  <span className="count">
                    {n}
                    {n === 200 ? '+' : ''}
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </div>

      {set.isError && <ErrorNotice error={set.error} title={t('Couldn’t change the report')} />}

      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} title={t('Couldn’t load the reports')} />
      ) : list.data.length === 0 ? (
        <div className="table-wrap">
          <Empty>{status === 'open' ? t('Nothing open. Answers students report in the app show up here.') : t('Nothing resolved yet.')}</Empty>
        </div>
      ) : (
        list.data.map((r) => <Report key={r.id} r={r} editor={editor} busy={set.isPending && set.variables?.id === r.id} onStatus={(s) => set.mutate({ id: r.id, status: s })} />)
      )}
      {list.data?.length === 200 && <p className="small faint">{t('The newest {n} are shown.', { n: 200 })}</p>}
    </div>
  );
}

function Report({ r, editor, busy, onStatus }: { r: MakoReport; editor: boolean; busy: boolean; onStatus: (s: Status) => void }) {
  return (
    <section className="card">
      <div className="page-head">
        <div>
          <div className="toolbar">
            <span className={`chip ${r.reason === 'offensive' ? 'danger' : 'warning'}`}>{REASON[r.reason] ? t(REASON[r.reason]!) : r.reason}</span>
            <span className="small muted">{KIND[r.kind] ? t(KIND[r.kind]!) : r.kind}</span>
          </div>
          <div className="small faint">
            {r.student.last_name} {r.student.first_name}, ID {r.student.id}, {dateTime(r.created_at)}
          </div>
          {r.note && <div className="small report-text">“{r.note}”</div>}
        </div>
        {r.status === 'open' ? (
          <button className="btn small" onClick={() => onStatus('resolved')} disabled={busy}>
            {t('Resolve')}
          </button>
        ) : (
          <div className="toolbar">
            <span className="small muted">
              {r.resolved_by}
              {r.resolved_at && <div className="faint">{dateTime(r.resolved_at)}</div>}
            </span>
            <button className="btn secondary small" onClick={() => onStatus('open')} disabled={busy}>
              {t('Reopen')}
            </button>
          </div>
        )}
      </div>
      <h3>
        {t('Question')}
        {editor && r.question_id && (
          <>
            {' '}
            <Link className="small" to={`/practice/questions/${r.question_id}`}>
              {t('Open the question')}
            </Link>
          </>
        )}
      </h3>
      {r.course_item && <div className="small faint">{r.course_item}</div>}
      <RichText text={r.question} />
      {r.asked && (
        <>
          <h3 style={{ marginTop: 16 }}>{t('The student asked')}</h3>
          <div className="report-text">{r.asked}</div>
        </>
      )}
      <h3 style={{ marginTop: 16 }}>{t('Mako answered')}</h3>
      <RichText text={r.answer} />
    </section>
  );
}
