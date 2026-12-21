import { Trophy } from 'lucide-react';
import { Link, useNavigate } from 'react-router';

import { useCompetitions, type Competition } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { msg, t, tn } from '../i18n';
import { dateTime } from '../lib/dates';

// Competitions (spec 26): timed contests students take once each. Editors
// make them here, from bank topics or questions reserved for them.

/** A competition's subject, marked for translation: show it with t(). */
export const SUBJECT_NAME: Record<Competition['subject'], string> = { math: msg('Math'), english: msg('Reading & Writing'), mixed: msg('Mixed') };

const STATUS: Record<Competition['status'], { label: string; tone: string }> = {
  draft: { label: msg('Draft'), tone: 'plain' },
  upcoming: { label: msg('Published, upcoming'), tone: 'accent' },
  live: { label: msg('Live'), tone: 'danger' },
  ended: { label: msg('Ended'), tone: 'plain' },
};

export function CompetitionStatus({ status }: { status: Competition['status'] }) {
  const s = STATUS[status];
  return <span className={`chip ${s.tone}`}>{t(s.label)}</span>;
}

/** "Math, from the bank, 30 min, prize": a competition's facts on one line. */
function facts(c: Competition): string {
  return [
    t(SUBJECT_NAME[c.subject]),
    c.source === 'reserved' ? t('reserved questions') : t('from the bank'),
    tn(c.minutes, '{n} min', '{n} min'),
    ...(c.prize ? [t('prize')] : []),
  ].join(', ');
}

export function CompetitionsPage() {
  const list = useCompetitions();
  const navigate = useNavigate();
  const rows = list.data?.competitions ?? [];
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Trophy} />
            {t('Competitions')}
          </h1>
          <p className="muted">{t('Timed contests every student with a phone can take, once. Answers stay hidden until the end.')}</p>
        </div>
        <Link className="btn" to="/competitions/new">
          {t('New competition')}
        </Link>
      </div>
      {list.isPending ? (
        <Loading />
      ) : list.isError ? (
        <ErrorNotice error={list.error} />
      ) : rows.length === 0 ? (
        <div className="table-wrap">
          <Empty>{t('No competitions yet. Make the first one: it stays a draft until you publish it.')}</Empty>
        </div>
      ) : (
        <div className="table-wrap">
          <table>
            <thead>
              <tr>
                <th>{t('Competition')}</th>
                <th>{t('Opens')}</th>
                <th>{t('Closes')}</th>
                <th className="num">{t('Questions')}</th>
                <th className="num">{t('Taken')}</th>
                <th>{t('Status')}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((c) => {
                const open = () => navigate(`/competitions/${c.id}`);
                return (
                  <tr key={c.id} className="clickable" tabIndex={0} onClick={open} onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && open()} aria-label={t('{name}: open', { name: c.title })}>
                    <td>
                      <b>{c.title}</b>
                      <div className="small muted">{facts(c)}</div>
                    </td>
                    <td className="nowrap small">{dateTime(c.starts_at)}</td>
                    <td className="nowrap small">{dateTime(c.ends_at)}</td>
                    <td className="num">{c.questions}</td>
                    <td className="num">{c.participants || <span className="faint">0</span>}</td>
                    <td>
                      <CompetitionStatus status={c.status} />
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
