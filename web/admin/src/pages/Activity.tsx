import { Activity } from 'lucide-react';

import { useActivityReport } from '../api/hooks';
import { ErrorNotice, Loading, PageIcon, Stat } from '../components/ui';
import { t } from '../i18n';
import { cap, longDate, monthYear } from '../lib/dates';

// Who uses the platform (spec 31): different people who were signed in and
// used it. Counts only; a parent counts by their child.

export function ActivityPage() {
  const report = useActivityReport();
  const d = report.data;
  const most = Math.max(1, ...(d?.days ?? []).map((x) => x.total));
  return (
    <div className="stack">
      <div className="page-head">
        <div>
          <h1>
            <PageIcon icon={Activity} />
            {t('Who uses the platform')}
          </h1>
          <p className="muted">{t('Different people who signed in and used it, the whole school. Counted since this report was switched on; nothing earlier is known.')}</p>
        </div>
      </div>
      {report.isPending ? (
        <Loading />
      ) : report.isError || !d ? (
        <ErrorNotice error={report.error} title={t('Couldn’t load the report')} />
      ) : (
        <>
          <div className="stats">
            <Stat value={d.today} label={t('Today')} />
            <Stat value={d.last_15} label={t('Last 15 days')} />
            <Stat value={d.last_30} label={t('Last 30 days')} />
            <Stat value={d.previous_count} label={cap(monthYear(d.previous_month))} />
          </div>
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>{t('Day')}</th>
                  <th className="num">{t('Students')}</th>
                  <th className="num">{t('Teachers')}</th>
                  <th className="num" title={t('Families: a parent counts by their child')}>
                    {t('Parents')}
                  </th>
                  <th className="num">{t('Everyone')}</th>
                  <th style={{ width: '34%' }} aria-hidden />
                </tr>
              </thead>
              <tbody>
                {d.days.map((day) => (
                  <tr key={day.date}>
                    <td className="nowrap">{cap(longDate(day.date))}</td>
                    <td className="num">{day.students}</td>
                    <td className="num">{day.teachers}</td>
                    <td className="num">{day.parents}</td>
                    <td className="num">
                      <strong>{day.total}</strong>
                    </td>
                    <td aria-hidden>
                      <span className="bar">
                        <span style={{ width: `${(100 * day.total) / most}%` }} />
                      </span>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}
