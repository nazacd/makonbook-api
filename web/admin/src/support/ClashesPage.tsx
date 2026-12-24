import { CalendarX } from 'lucide-react';
import { Link } from 'react-router';

import { useSupportClashes } from '../api/hooks';
import { Empty, ErrorNotice, Loading, PageIcon } from '../components/ui';
import { t } from '../i18n';
import { dateTime } from '../lib/dates';

// Support teachers with two teachers whose lessons now start within 15
// minutes of each other on a weekday (spec 43.2): found after each HolliHop
// sync, when a schedule changed; the managers are told once in the admins'
// chat. Detach one of the teachers on the support teacher's page.

export function SupportClashesPage() {
  const q = useSupportClashes();
  if (q.isPending) return <Loading />;
  if (q.isError) return <ErrorNotice error={q.error} />;
  const clashes = q.data.clashes;
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={CalendarX} />
            {t('Clashes')}
          </h1>
          <p className="muted">{t('A support teacher checks homework at the start of each lesson, so two of their teachers can’t have lessons starting less than 15 minutes apart. These came from schedule changes in HolliHop: give one of the teachers another support teacher.')}</p>
        </div>
      </div>
      {clashes.length === 0 ? (
        <Empty>{t('No clashes.')}</Empty>
      ) : (
        <div className="panel">
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Support teacher')}</th>
                  <th>{t('Teachers')}</th>
                  <th>{t('Lessons')}</th>
                  <th>{t('Found')}</th>
                  <th>{t('Status')}</th>
                </tr>
              </thead>
              <tbody>
                {clashes.map((c) => (
                  <tr key={c.id}>
                    <td>
                      <Link to={`/support/teachers/${c.support_teacher.id}`}>{c.support_teacher.name}</Link>
                      <div className="small faint">{c.office}</div>
                    </td>
                    <td className="small">{c.teachers.map((x) => x.name).join(', ')}</td>
                    <td className="small">
                      {c.overlaps.map((o, i) => (
                        <div key={i}>
                          {t('{days}: {a} at {at} and {b} at {bt}', { days: o.weekdays, a: o.a.group.name, at: o.a.starts, b: o.b.group.name, bt: o.b.starts })}
                        </div>
                      ))}
                    </td>
                    <td className="small nowrap">{dateTime(c.found_at)}</td>
                    <td className="small nowrap">
                      {c.resolved_at ? <span className="chip success">{t('Resolved {when}', { when: dateTime(c.resolved_at) })}</span> : <span className="chip danger">{t('Open|clash')}</span>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </div>
  );
}
